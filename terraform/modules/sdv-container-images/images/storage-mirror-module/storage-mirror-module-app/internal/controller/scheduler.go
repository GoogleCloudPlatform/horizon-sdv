// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package controller

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
)

// Scheduler turns cron schedules into sync requests (annotation sync-requested-at). It runs on the leader only.
type Scheduler struct {
	Client client.Client
	// APIReader reads from the API server; a tick that fires decides on the live mirror.
	APIReader client.Reader
	Namespace string
	Interval  time.Duration
	// MissedWindow is how far back a tick missed during downtime still fires once.
	MissedWindow time.Duration
	Now          func() time.Time
	last         time.Time
	// failed holds, per mirror, the start of the window whose tick could not be requested; it is tried again.
	failed map[string]time.Time
	// failedAll is the same for scheduleAll; zero when every mirror of the last batch was requested.
	failedAll time.Time
}

// conditionScheduleAll tells whether spec.scheduleAll of the StorageMirrorConfig can be used.
const conditionScheduleAll = "ScheduleAllValid"

// jenkinsHash finds the H of a Jenkins cron, but not the one in THU.
var jenkinsHash = regexp.MustCompile(`(^|[^A-Za-z])H([^A-Za-z]|$)`)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// NeedLeaderElection keeps the scheduler on the leader.
func (s *Scheduler) NeedLeaderElection() bool { return true }

// Start runs until ctx ends.
func (s *Scheduler) Start(ctx context.Context) error {
	interval := s.Interval
	if interval == 0 {
		interval = time.Minute
	}
	window := s.MissedWindow
	if window == 0 {
		window = time.Hour
	}
	s.last = s.now().Add(-window)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := s.Tick(ctx); err != nil {
			log.FromContext(ctx).Error(err, "scheduler tick")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) live() client.Reader {
	if s.APIReader != nil {
		return s.APIReader
	}
	return s.Client
}

// Tick requests syncs for every schedule that fired since the previous tick.
func (s *Scheduler) Tick(ctx context.Context) error {
	now := s.now()
	from := s.last
	if from.IsZero() {
		from = now.Add(-time.Minute)
	}
	var cfg smv1.StorageMirrorConfig
	if err := s.live().Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: smv1.ConfigName}, &cfg); client.IgnoreNotFound(err) != nil {
		return err
	} else if err != nil {
		s.last = now
		return nil
	}
	if VolumeRefusal(&cfg) != "" {
		// Ticks from this time are not made up for on a new volume.
		s.last, s.failed, s.failedAll = now, nil, time.Time{}
		return nil
	}
	var list smv1.StorageMirrorList
	if err := s.Client.List(ctx, &list, client.InNamespace(s.Namespace)); err != nil {
		return err
	}
	s.last = now
	retry := s.failed
	s.failed = map[string]time.Time{}
	for i := range list.Items {
		m := &list.Items[i]
		if m.Spec.Suspend || !m.DeletionTimestamp.IsZero() {
			continue
		}
		since := from
		if t, ok := retry[m.Name]; ok {
			since = t
		}
		due, err := DueAt(m, cfg.Spec.Schedules, since, now)
		if err != nil {
			log.FromContext(ctx).Error(err, "schedule", "mirror", m.Name)
			continue
		}
		if due.IsZero() || startedSince(m, due) {
			continue
		}
		req := SyncRequest{Mirror: client.ObjectKeyFromObject(m), By: dispatch.SchedulerUser, From: dispatch.SubmittedFromAPI}
		if _, err := RequestSync(ctx, s.Client, s.live(), req, now); err != nil {
			log.FromContext(ctx).Error(err, "request scheduled sync", "mirror", m.Name)
			if !errors.Is(err, ErrMirrorSuspended) && !errors.Is(err, ErrMirrorDeleting) {
				s.failed[m.Name] = since
			}
		}
	}
	s.scheduleAll(ctx, cfg.Spec.ScheduleAll, list.Items, from, now)
	return nil
}

// scheduleAll starts one batch over the mirrors of the given kinds when spec.scheduleAll fired since from. It runs after
// the per-mirror schedules, so a mirror whose own schedule fires at the same time has its request already and the batch
// joins it. The batch id comes from the tick: a tick that is repeated after a failure or a restart asks only the mirrors
// that are not in the batch yet.
func (s *Scheduler) scheduleAll(ctx context.Context, all *smv1.ScheduleAllSpec, mirrors []smv1.StorageMirror, from, now time.Time) {
	if !s.failedAll.IsZero() {
		from = s.failedAll
	}
	s.failedAll = time.Time{}
	if all == nil || !all.Enabled {
		return
	}
	logger := log.FromContext(ctx)
	opts, err := ValidateScheduleAll(all)
	if err != nil {
		logger.Error(err, "scheduleAll")
		return
	}
	due, err := latestTick(all.Cron, "", from, now)
	if err != nil || due.IsZero() {
		return
	}
	names := SelectMirrors(mirrors, scheduleAllKinds(all))
	if len(names) == 0 {
		logger.Info("scheduleAll fired but selects no mirror", "tick", due)
		return
	}
	batch := Batch{ID: scheduledBatchID(due), Size: len(names), At: due}
	for _, name := range names {
		req := SyncRequest{Mirror: client.ObjectKey{Namespace: s.Namespace, Name: name}, By: dispatch.SchedulerUser, From: dispatch.SubmittedFromAPI,
			Options: opts, Batch: batch, Due: due}
		// A mirror that was suspended or deleted since the list is not asked again.
		if ans, err := RequestSync(ctx, s.Client, s.live(), req, now); err != nil {
			logger.Error(err, "request scheduled batch sync", "mirror", name, "batchId", batch.ID)
			if !ans.InBatch && !apierrors.IsNotFound(err) {
				s.failedAll = from
			}
		}
	}
	logger.Info("scheduleAll fired", "tick", due, "batchId", batch.ID, "mirrors", len(names))
}

func scheduleAllKinds(all *smv1.ScheduleAllSpec) []string {
	if len(all.Kinds) == 0 {
		return []string{"repo"}
	}
	return all.Kinds
}

// DueAt returns the latest schedule tick in (from, now] that applies to the mirror, or zero.
func DueAt(m *smv1.StorageMirror, schedules []smv1.ScheduleSpec, from, now time.Time) (time.Time, error) {
	var latest time.Time
	check := func(expr, tz string) error {
		t, err := latestTick(expr, tz, from, now)
		if t.After(latest) {
			latest = t
		}
		return err
	}
	switch m.Spec.Schedule {
	case smv1.ScheduleNone:
		return time.Time{}, nil
	case "", smv1.ScheduleInherit:
		for _, s := range schedules {
			if s.Selector != nil {
				sel, err := metav1.LabelSelectorAsSelector(s.Selector)
				if err != nil {
					return time.Time{}, err
				}
				if !sel.Matches(labels.Set(m.Labels)) {
					continue
				}
			}
			if err := check(s.Cron, s.TimeZone); err != nil {
				return time.Time{}, err
			}
		}
	default:
		if err := check(m.Spec.Schedule, "UTC"); err != nil {
			return time.Time{}, err
		}
	}
	return latest, nil
}

// latestTick returns the latest tick of a cron expression in (from, now], or zero. An empty time zone means UTC.
func latestTick(expr, tz string, from, now time.Time) (time.Time, error) {
	loc := time.UTC
	if tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			return time.Time{}, fmt.Errorf("time zone %q: %w", tz, err)
		}
		loc = l
	}
	sched, err := cronParser.Parse(expr)
	if err != nil {
		return time.Time{}, fmt.Errorf("cron %q: %w", expr, err)
	}
	var latest time.Time
	// Next returns the zero time for an expression with no match (for example 0 0 30 2 *).
	for t := sched.Next(from.In(loc)); !t.IsZero() && !t.After(now); t = sched.Next(t) {
		latest = t
	}
	return latest, nil
}

// ValidateSchedule rejects a cron expression that does not parse or never fires (Next finds no tick within five
// years, for example 0 0 30 2 *). An empty time zone means UTC.
func ValidateSchedule(expr, tz string) error {
	loc := time.UTC
	if tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			return fmt.Errorf("time zone %q: %w", tz, err)
		}
		loc = l
	}
	sched, err := cronParser.Parse(expr)
	if err != nil {
		return fmt.Errorf("cron %q: %w", expr, err)
	}
	if sched.Next(time.Now().In(loc)).IsZero() {
		return fmt.Errorf("cron %q never fires", expr)
	}
	return nil
}

// ValidateSchedules checks every StorageMirrorConfig schedule.
func ValidateSchedules(schedules []smv1.ScheduleSpec) error {
	for _, s := range schedules {
		if err := ValidateSchedule(s.Cron, s.TimeZone); err != nil {
			return fmt.Errorf("schedule %s: %w", s.Name, err)
		}
	}
	return nil
}

// ValidateScheduleAll checks an enabled spec.scheduleAll and returns the options for its runs.
func ValidateScheduleAll(all *smv1.ScheduleAllSpec) (dispatch.RunOptions, error) {
	if jenkinsHash.MatchString(all.Cron) {
		return dispatch.RunOptions{}, errors.New("Jenkins hashed cron (H) is not supported; use explicit minutes and hours (UTC)")
	}
	if len(strings.Fields(all.Cron)) != 5 {
		return dispatch.RunOptions{}, fmt.Errorf("cron %q: must have five fields (minute, hour, day of month, month, day of week; UTC)", all.Cron)
	}
	if err := ValidateSchedule(all.Cron, ""); err != nil {
		return dispatch.RunOptions{}, err
	}
	if err := ValidateKinds(scheduleAllKinds(all)); err != nil {
		return dispatch.RunOptions{}, err
	}
	var gc, timeout *string
	if all.GC != "" {
		gc = &all.GC
	}
	if all.SyncTimeout != "" {
		timeout = &all.SyncTimeout
	}
	return dispatch.ParseRunOptions(gc, timeout, "syncTimeout")
}

func startedSince(m *smv1.StorageMirror, t time.Time) bool {
	if m.Status.CurrentRun != nil || PendingRequest(m) != "" {
		return true
	}
	if lr := m.Status.LastRun; lr != nil && lr.StartedAt != nil && !lr.StartedAt.Time.Before(t) {
		return true
	}
	return false
}
