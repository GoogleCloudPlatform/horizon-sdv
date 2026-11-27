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
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"mtk-connect-module/internal/mtk"
)

const (
	// defaultOfflineGrace is how long an hz-* agent may stay offline before its testbench is deleted.
	// The design sets offlineGracePeriod to 2h. ORPHAN_OFFLINE_GRACE overrides it.
	// 15m is shorter than an Android VM boot, so an agent that has not connected yet would be removed mid-run.
	defaultOfflineGrace = 2 * time.Hour

	// defaultSweepInterval matches the design's offlineGC interval.
	defaultSweepInterval = 15 * time.Minute
)

// SweepAPI is the part of the MTK Connect client the orphan sweeper needs.
type SweepAPI interface {
	ListAgents(ctx context.Context) ([]mtk.Agent, error)
	DeleteAgent(ctx context.Context, id string) error
	DeleteRegistration(ctx context.Context, name string) error
}

// OrphanSweeper deletes MTK Connect agents this controller created once they have no testbench,
// and deletes a testbench that has spec.maxLifetime and whose agent has been offline longer than Grace.
// A testbench without spec.maxLifetime is kept until someone deletes it, whatever its agent does.
// Agents whose registration does not start with hz- are left alone.
type OrphanSweeper struct {
	Client client.Client
	// Direct reads Secrets and writes Events without the cache. The cache would list every Secret,
	// and this account may only get the named ones.
	Direct client.Client

	ManagerNamespace string
	InstanceName     string
	WatchNamespaces  []string

	Grace    time.Duration
	Interval time.Duration

	NewAPI func(serverURL, username, key string) SweepAPI
	Now    func() time.Time

	// pendingRegs are hz-* registrations whose agent was deleted but whose registration delete failed.
	// The agent is gone on the next sweep, so the name has to be remembered here or the registration leaks.
	pendingRegs map[string]struct{}
}

// ParseOfflineGrace parses ORPHAN_OFFLINE_GRACE. An empty value is the 2h default.
func ParseOfflineGrace(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultOfflineGrace, nil
	}
	return time.ParseDuration(raw)
}

// NeedLeaderElection keeps a single sweeper running when the manager has several replicas.
func (s *OrphanSweeper) NeedLeaderElection() bool { return true }

// Start sweeps immediately and then on Interval until the manager stops.
func (s *OrphanSweeper) Start(ctx context.Context) error {
	s.sweep(ctx)
	ticker := time.NewTicker(s.interval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.sweep(ctx)
		}
	}
}

func (s *OrphanSweeper) interval() time.Duration {
	if s.Interval > 0 {
		return s.Interval
	}
	return defaultSweepInterval
}

func (s *OrphanSweeper) grace() time.Duration {
	if s.Grace > 0 {
		return s.Grace
	}
	return defaultOfflineGrace
}

func (s *OrphanSweeper) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *OrphanSweeper) sweep(ctx context.Context) {
	logger := log.FromContext(ctx).WithName("orphan-sweeper")
	if s.NewAPI == nil {
		return
	}
	secretReader := s.Direct
	if secretReader == nil {
		secretReader = s.Client
	}
	conn, err := loadConnection(ctx, s.Client, secretReader, s.ManagerNamespace, s.instanceName())
	if err != nil {
		logger.Info("MTK Connect is not reachable; leaving agents in place", "reason", err.Error())
		return
	}
	api := s.NewAPI(conn.ServerURL, conn.Username, conn.Key)
	if err := s.Sweep(ctx, api); err != nil {
		logger.Error(err, "orphan sweep failed")
	}
}

func (s *OrphanSweeper) instanceName() string {
	if s.InstanceName != "" {
		return s.InstanceName
	}
	return instanceObjectDefault
}

// Sweep applies the orphan rules against an already connected API. A failure on one agent or one
// testbench is kept and the sweep goes on with the next one, so a record MTK Connect refuses to
// delete does not hide the others. The failures are returned together.
func (s *OrphanSweeper) Sweep(ctx context.Context, api SweepAPI) error {
	agents, err := api.ListAgents(ctx)
	if err != nil {
		return err
	}
	byReg, err := s.testbenchesByRegistration(ctx)
	if err != nil {
		return err
	}
	errs := s.retryPendingRegistrations(ctx, api)
	now := s.now()
	for _, agent := range agents {
		if !strings.HasPrefix(agent.Registration, registrationPrefix) {
			continue
		}
		if err := s.sweepAgent(ctx, api, agent, byReg[agent.Registration], now); err != nil {
			errs = append(errs, fmt.Errorf("agent %s (registration %s): %w", agent.ID, agent.Registration, err))
		}
	}
	return errors.Join(errs...)
}

// sweepAgent applies the rules to one hz-* agent. tb is its testbench, nil when it has none.
func (s *OrphanSweeper) sweepAgent(ctx context.Context, api SweepAPI, agent mtk.Agent, tb *unstructured.Unstructured, now time.Time) error {
	logger := log.FromContext(ctx).WithName("orphan-sweeper")
	if tb == nil {
		logger.Info("deleting hz-* agent with no testbench", "agent", agent.ID, "registration", agent.Registration)
		if err := api.DeleteAgent(ctx, agent.ID); err != nil {
			return err
		}
		return s.deleteRegistration(ctx, api, agent.Registration)
	}
	if tb.GetDeletionTimestamp() != nil {
		return nil
	}
	if agent.Online {
		return s.clearOffline(ctx, tb)
	}
	// The offline rule is for testbenches a pipeline made, and those set spec.maxLifetime. The CRD
	// says a testbench without it stays until someone deletes it, so it is not marked or deleted here.
	if lifetime, _, _ := unstructured.NestedString(tb.Object, "spec", "maxLifetime"); strings.TrimSpace(lifetime) == "" {
		return nil
	}
	since := offlineSince(tb)
	if since.IsZero() {
		if err := s.markOffline(ctx, tb, now); err != nil {
			return err
		}
		since = now
	}
	if now.Before(since.Add(s.grace())) {
		return nil
	}
	logger.Info("deleting testbench whose agent stayed offline", "namespace", tb.GetNamespace(), "name", tb.GetName(), "registration", agent.Registration)
	tb.SetGroupVersionKind(TestbenchGVK)
	if err := s.Client.Delete(ctx, tb); err != nil {
		// Already gone is the wanted result.
		return client.IgnoreNotFound(err)
	}
	if s.Direct != nil {
		recordEvent(ctx, s.Direct, tb, now, corev1.EventTypeNormal, "AgentOffline", "deleting the testbench: its agent stayed offline for "+s.grace().String())
	}
	return nil
}

func (s *OrphanSweeper) testbenchesByRegistration(ctx context.Context) (map[string]*unstructured.Unstructured, error) {
	namespaces := s.WatchNamespaces
	if len(namespaces) == 0 && s.ManagerNamespace != "" {
		namespaces = []string{s.ManagerNamespace}
	}
	out := map[string]*unstructured.Unstructured{}
	for _, ns := range namespaces {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(TestbenchGVK.GroupVersion().WithKind(KindTestbench + "List"))
		if err := s.Client.List(ctx, list, client.InNamespace(ns)); err != nil {
			return nil, err
		}
		for i := range list.Items {
			tb := list.Items[i].DeepCopy()
			tb.SetGroupVersionKind(TestbenchGVK)
			// status.registration is written after the agent exists. registrationFor is the name the
			// controller uses for that create, so an agent is not treated as an orphan in the gap.
			reg, _, _ := unstructured.NestedString(tb.Object, "status", "registration")
			if reg != "" {
				out[reg] = tb
			}
			expected := registrationFor(tb.GetNamespace(), tb.GetName(), string(tb.GetUID()))
			if _, exists := out[expected]; !exists {
				out[expected] = tb
			}
		}
	}
	return out, nil
}

// retryPendingRegistrations tries every remembered registration and returns the ones that failed again.
func (s *OrphanSweeper) retryPendingRegistrations(ctx context.Context, api SweepAPI) []error {
	var errs []error
	for name := range s.pendingRegs {
		if err := s.deleteRegistration(ctx, api, name); err != nil {
			errs = append(errs, fmt.Errorf("registration %s: %w", name, err))
		}
	}
	return errs
}

func (s *OrphanSweeper) deleteRegistration(ctx context.Context, api SweepAPI, name string) error {
	if err := api.DeleteRegistration(ctx, name); err != nil {
		if s.pendingRegs == nil {
			s.pendingRegs = map[string]struct{}{}
		}
		s.pendingRegs[name] = struct{}{}
		return err
	}
	delete(s.pendingRegs, name)
	return nil
}

func offlineSince(tb *unstructured.Unstructured) time.Time {
	raw := tb.GetAnnotations()[AnnotationOfflineSince]
	if raw == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func (s *OrphanSweeper) markOffline(ctx context.Context, tb *unstructured.Unstructured, now time.Time) error {
	if tb.GetAnnotations()[AnnotationOfflineSince] != "" {
		return nil
	}
	orig := tb.DeepCopy()
	ann := tb.GetAnnotations()
	if ann == nil {
		ann = map[string]string{}
	}
	ann[AnnotationOfflineSince] = now.UTC().Format(time.RFC3339)
	tb.SetAnnotations(ann)
	return s.Client.Patch(ctx, tb, client.MergeFrom(orig))
}

func (s *OrphanSweeper) clearOffline(ctx context.Context, tb *unstructured.Unstructured) error {
	if tb.GetAnnotations()[AnnotationOfflineSince] == "" {
		return nil
	}
	// A JSON merge patch removes a key only when the patch sets it to null.
	patch := []byte(fmt.Sprintf(`{"metadata":{"annotations":{%q:null}}}`, AnnotationOfflineSince))
	return s.Client.Patch(ctx, tb, client.RawPatch(types.MergePatchType, patch))
}
