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
	"encoding/json"
	stderrors "errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

const mtkConnectModuleName = "mtk-connect"

const mtkConnectAPIGroup = "mtkconnect.horizon-sdv.io"

// defaultMTKTestbenchNamespaceSuffixes matches gitops/modules/mtk-connect-module/values.yaml.
// Used only when the operator Application is missing or its Helm values omit the list.
var defaultMTKTestbenchNamespaceSuffixes = []string{"workflows", "jenkins"}

func mtkConnectOperatorAppName(moduleName string) string {
	return "mod-" + moduleName + "-operator"
}

// mtkDrainPollInterval and mtkDrainStageTimeout are vars so tests can shorten them.
// Each drain step gets 20 minutes. A module disable removes nothing by force: a timeout fails
// the disable and the caller leaves the module enabled. Platform teardown is the one exception,
// see DrainMTKConnectForPlatformTeardown.
var (
	mtkDrainPollInterval = 10 * time.Second
	mtkDrainStageTimeout = 20 * time.Minute
)

// mtkConnectIntegrationAppName is the child Application that renders the MTKConnectInstance
// (gitops/modules/mtk-connect-module/templates/application-integration.yaml). It is the only drained
// object Argo CD owns: testbenches and devices are created by pipelines and by users.
func mtkConnectIntegrationAppName(moduleName string) string {
	return "mod-" + moduleName + "-integration"
}

func mtkGVK(kind string) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: mtkConnectAPIGroup, Version: "v1alpha1", Kind: kind}
}

// pauseMTKConnectIntegrationForDrain stops Argo CD self-heal from recreating the MTKConnectInstance after
// the drain deletes it. The operator Application is left alone, so the controller keeps running and
// releases the testbench and device finalizers. A missing Application is already drained.
func pauseMTKConnectIntegrationForDrain(ctx context.Context, c client.Client, argocdNamespace, moduleName string) error {
	if moduleName != mtkConnectModuleName {
		return nil
	}
	if err := setArgoCDApplicationSkipReconcile(ctx, c, argocdNamespace, mtkConnectIntegrationAppName(moduleName), true); err != nil {
		return fmt.Errorf("pause MTK Connect integration Application for drain: %w", err)
	}
	return nil
}

// resumeMTKConnectIntegrationAfterFailedDrain clears the pause after a drain error and leaves the module enabled.
// Self-heal is still on, so Argo CD creates the MTKConnectInstance again if the drain had deleted it.
// It uses a fresh context so a cancelled disable request can still reach the API server.
func resumeMTKConnectIntegrationAfterFailedDrain(ctx context.Context, c client.Client, argocdNamespace, moduleName string) error {
	if moduleName != mtkConnectModuleName {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), resumeCloudWorkstationsCoreCleanupTimeout)
	defer cancel()
	if err := setArgoCDApplicationSkipReconcile(cleanupCtx, c, argocdNamespace, mtkConnectIntegrationAppName(moduleName), false); err != nil {
		return fmt.Errorf("resume MTK Connect integration Application after failed drain: %w", err)
	}
	return nil
}

// completeMTKConnectIntegrationDrain turns self-heal off and resumes reconciliation, so the parent
// Application can prune the integration Application without Argo CD recreating the MTKConnectInstance.
func completeMTKConnectIntegrationDrain(ctx context.Context, c client.Client, argocdNamespace, moduleName string) error {
	if moduleName != mtkConnectModuleName {
		return nil
	}
	return finishMTKConnectIntegrationDrain(ctx, c, argocdNamespace, moduleName, false)
}

// recoverMTKConnectIntegrationAfterIncompleteCompletion restores self-heal when completion failed
// after turning it off but before clearing skip-reconcile.
func recoverMTKConnectIntegrationAfterIncompleteCompletion(ctx context.Context, c client.Client, argocdNamespace, moduleName string) error {
	if moduleName != mtkConnectModuleName {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), resumeCloudWorkstationsCoreCleanupTimeout)
	defer cancel()
	if err := finishMTKConnectIntegrationDrain(cleanupCtx, c, argocdNamespace, moduleName, true); err != nil {
		return fmt.Errorf("recover MTK Connect integration Application after incomplete drain completion: %w", err)
	}
	return nil
}

func finishMTKConnectIntegrationDrain(ctx context.Context, c client.Client, argocdNamespace, moduleName string, selfHeal bool) error {
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(argoCDApplicationGVK)
	key := client.ObjectKey{Namespace: argocdNamespace, Name: mtkConnectIntegrationAppName(moduleName)}
	if err := c.Get(ctx, key, app); err != nil {
		return client.IgnoreNotFound(err)
	}
	heal := "false"
	if selfHeal {
		heal = "true"
	}
	patch := client.RawPatch(types.MergePatchType, []byte(fmt.Sprintf(`{"spec":{"syncPolicy":{"automated":{"selfHeal":%s}}}}`, heal)))
	if err := c.Patch(ctx, app, patch); err != nil {
		return fmt.Errorf("set self-heal=%s on MTK Connect integration Application: %w", heal, err)
	}
	if err := setArgoCDApplicationSkipReconcile(ctx, c, argocdNamespace, mtkConnectIntegrationAppName(moduleName), false); err != nil {
		return fmt.Errorf("resume MTK Connect integration Application after drain: %w", err)
	}
	return nil
}

// mtkStageTimeoutError is returned when the objects of one stage are still present after
// mtkDrainStageTimeout. Only this error lets the platform teardown remove finalizers.
type mtkStageTimeoutError struct {
	message string
}

func (e *mtkStageTimeoutError) Error() string { return e.message }

func isMTKStageTimeout(err error) bool {
	var timeout *mtkStageTimeoutError
	return stderrors.As(err, &timeout)
}

// DrainMTKConnectModule deletes devices, then testbenches, in every testbench namespace this
// environment uses, waits until their finalizers are gone, then deletes the MTKConnectInstance
// and waits for it. Namespaces are prefix + each entry of the operator Application's Helm
// testbenchNamespaceSuffixes (the list the controller watches). Chart defaults apply only when
// that Application is missing. A timeout or a failure to read the Application returns an error
// and does not remove finalizers. It is a no-op for every other module.
func DrainMTKConnectModule(ctx context.Context, c client.Client, argocdNamespace, moduleName, moduleConfig string) error {
	return drainMTKConnect(ctx, c, argocdNamespace, moduleName, moduleConfig, false)
}

// DrainMTKConnectForPlatformTeardown is the drain for platform destruction without the drain gate,
// when Argo CD is already removing the platform and the MTK Connect controller or server may be gone.
// A testbench or device whose finalizer nobody releases must not stop the teardown of the whole
// platform. So when a stage times out, the finalizers of this API group are removed from the objects
// of that stage that are already being deleted, and the stage is waited for once more. Finalizers of
// other owners are left in place. The agents and keys those finalizers stood for live in the
// MTK Connect database, which goes with the platform. A module disable keeps using
// DrainMTKConnectModule.
func DrainMTKConnectForPlatformTeardown(ctx context.Context, c client.Client, argocdNamespace, moduleName, moduleConfig string) error {
	return drainMTKConnect(ctx, c, argocdNamespace, moduleName, moduleConfig, true)
}

func drainMTKConnect(ctx context.Context, c client.Client, argocdNamespace, moduleName, moduleConfig string, bestEffort bool) error {
	if moduleName != mtkConnectModuleName {
		return nil
	}
	prefix := NamespacePrefixFromModuleConfig(moduleConfig)
	namespaces, err := mtkDrainNamespaces(ctx, c, argocdNamespace, moduleName, prefix)
	if err != nil {
		return err
	}
	logger := log.FromContext(ctx).WithName("mtk-connect-drain")
	for _, ns := range namespaces {
		if err := drainMTKStage(ctx, c, ns, "MTKConnectDevice", bestEffort); err != nil {
			return err
		}
		if err := drainMTKStage(ctx, c, ns, "MTKConnectTestbench", bestEffort); err != nil {
			return err
		}
		logger.Info("namespace drained", "namespace", ns)
	}
	return drainMTKStage(ctx, c, prefix+"mtk-connect", "MTKConnectInstance", bestEffort)
}

// mtkDrainNamespaces returns prefix + each testbench namespace suffix for this environment.
// Exact names only: a HasPrefix scan would also match a sibling environment whose prefix
// extends this one (for example sbx- matching sbx-2-workflows).
func mtkDrainNamespaces(ctx context.Context, c client.Client, argocdNamespace, moduleName, prefix string) ([]string, error) {
	suffixes, err := testbenchNamespaceSuffixesForDrain(ctx, c, argocdNamespace, moduleName)
	if err != nil {
		return nil, err
	}
	found := map[string]struct{}{}
	for _, suffix := range suffixes {
		found[prefix+suffix] = struct{}{}
	}
	return orderMTKDrainNamespaces(found, prefix), nil
}

func orderMTKDrainNamespaces(found map[string]struct{}, prefix string) []string {
	var out []string
	for _, suffix := range defaultMTKTestbenchNamespaceSuffixes {
		ns := prefix + suffix
		if _, ok := found[ns]; ok {
			out = append(out, ns)
			delete(found, ns)
		}
	}
	extras := make([]string, 0, len(found))
	for ns := range found {
		extras = append(extras, ns)
	}
	sort.Strings(extras)
	return append(out, extras...)
}

func testbenchNamespaceSuffixesForDrain(ctx context.Context, c client.Client, argocdNamespace, moduleName string) ([]string, error) {
	suffixes, err := testbenchNamespaceSuffixesFromOperatorApp(ctx, c, argocdNamespace, moduleName)
	if err != nil {
		return nil, err
	}
	if len(suffixes) > 0 {
		return suffixes, nil
	}
	out := make([]string, len(defaultMTKTestbenchNamespaceSuffixes))
	copy(out, defaultMTKTestbenchNamespaceSuffixes)
	return out, nil
}

// testbenchNamespaceSuffixesFromOperatorApp reads Helm values from the operator Application.
// NotFound and an empty/absent suffix list mean "use chart defaults" (nil, nil). Any other
// API or parse error fails the drain so a custom suffix is not skipped while the instance is deleted.
func testbenchNamespaceSuffixesFromOperatorApp(ctx context.Context, c client.Client, argocdNamespace, moduleName string) ([]string, error) {
	if strings.TrimSpace(argocdNamespace) == "" || strings.TrimSpace(moduleName) == "" {
		return nil, nil
	}
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(argoCDApplicationGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: argocdNamespace, Name: mtkConnectOperatorAppName(moduleName)}, app); err != nil {
		if errors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get MTK Connect operator Application %s/%s: %w", argocdNamespace, mtkConnectOperatorAppName(moduleName), err)
	}
	values, found, err := unstructured.NestedString(app.Object, "spec", "source", "helm", "values")
	if err != nil {
		return nil, fmt.Errorf("read helm values from MTK Connect operator Application: %w", err)
	}
	if !found || strings.TrimSpace(values) == "" {
		return nil, nil
	}
	var m map[string]interface{}
	if err := yaml.Unmarshal([]byte(values), &m); err != nil {
		return nil, fmt.Errorf("parse operator Application helm values: %w", err)
	}
	return stringListFromInterface(m["testbenchNamespaceSuffixes"]), nil
}

func stringListFromInterface(v interface{}) []string {
	if v == nil {
		return nil
	}
	switch t := v.(type) {
	case []interface{}:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s := strings.TrimSpace(fmt.Sprint(item))
			if s == "" || s == "<nil>" {
				continue
			}
			out = append(out, s)
		}
		return out
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func drainMTKStage(ctx context.Context, c client.Client, namespace, kind string, bestEffort bool) error {
	err := drainMTKKind(ctx, c, namespace, kind)
	if err == nil || !bestEffort || !isMTKStageTimeout(err) {
		return err
	}
	log.FromContext(ctx).WithName("mtk-connect-drain").Info(
		"platform teardown removing MTK Connect finalizers that were not released", "kind", kind, "namespace", namespace)
	if err := removeMTKFinalizersFromDeleting(ctx, c, namespace, mtkGVK(kind)); err != nil {
		return err
	}
	return drainMTKKind(ctx, c, namespace, kind)
}

// removeMTKFinalizersFromDeleting removes the finalizers of this API group from objects of gvk that
// are already being deleted. It is a merge patch, so a concurrent status write by the controller
// does not make it fail with a conflict.
func removeMTKFinalizersFromDeleting(ctx context.Context, c client.Client, namespace string, gvk schema.GroupVersionKind) error {
	items, err := listMTKKind(ctx, c, namespace, gvk)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].GetDeletionTimestamp().IsZero() {
			continue
		}
		var kept []string
		for _, f := range items[i].GetFinalizers() {
			if !strings.HasPrefix(f, mtkConnectAPIGroup+"/") {
				kept = append(kept, f)
			}
		}
		if len(kept) == len(items[i].GetFinalizers()) {
			continue
		}
		// A nil list becomes null, which removes the field.
		body, err := json.Marshal(map[string]interface{}{"metadata": map[string]interface{}{"finalizers": kept}})
		if err != nil {
			return err
		}
		obj := items[i].DeepCopy()
		obj.SetGroupVersionKind(gvk)
		if err := c.Patch(ctx, obj, client.RawPatch(types.MergePatchType, body)); err != nil && !errors.IsNotFound(err) {
			return fmt.Errorf("remove MTK Connect finalizers from %s %q in namespace %q: %w", gvk.Kind, obj.GetName(), namespace, err)
		}
	}
	return nil
}

func drainMTKKind(ctx context.Context, c client.Client, namespace, kind string) error {
	logger := log.FromContext(ctx).WithName("mtk-connect-drain")
	gvk := mtkGVK(kind)
	deadline := time.Now().Add(mtkDrainStageTimeout)
	var last string
	for {
		if err := deleteMTKKind(ctx, c, namespace, gvk); err != nil {
			return err
		}
		blocking, err := listMTKKind(ctx, c, namespace, gvk)
		if err != nil {
			return err
		}
		if len(blocking) == 0 {
			return nil
		}
		names := make([]string, 0, len(blocking))
		for i := range blocking {
			names = append(names, blocking[i].GetName())
		}
		desc := strings.Join(names, ", ")
		if desc != last {
			logger.Info("waiting for objects to be removed", "kind", kind, "namespace", namespace, "remaining", desc)
			last = desc
		}
		if !time.Now().Before(deadline) {
			return &mtkStageTimeoutError{message: fmt.Sprintf("timed out after %s waiting for %s objects to be removed from namespace %q; still present: %s",
				mtkDrainStageTimeout, kind, namespace, desc)}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(mtkDrainPollInterval):
		}
	}
}

func deleteMTKKind(ctx context.Context, c client.Client, namespace string, gvk schema.GroupVersionKind) error {
	items, err := listMTKKind(ctx, c, namespace, gvk)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].GetDeletionTimestamp() != nil {
			continue
		}
		obj := items[i].DeepCopy()
		obj.SetGroupVersionKind(gvk)
		if err := c.Delete(ctx, obj); err != nil && !errors.IsNotFound(err) {
			return fmt.Errorf("delete %s %q in namespace %q: %w", gvk.Kind, obj.GetName(), namespace, err)
		}
	}
	return nil
}

func listMTKKind(ctx context.Context, c client.Client, namespace string, gvk schema.GroupVersionKind) ([]unstructured.Unstructured, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(schema.GroupVersionKind{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind + "List"})
	opts := []client.ListOption{}
	if namespace != "" {
		opts = append(opts, client.InNamespace(namespace))
	}
	if err := c.List(ctx, list, opts...); err != nil {
		if errors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil, nil
		}
		if namespace == "" {
			return nil, fmt.Errorf("list %s cluster-wide: %w", gvk.Kind, err)
		}
		return nil, fmt.Errorf("list %s in namespace %q: %w", gvk.Kind, namespace, err)
	}
	return list.Items, nil
}
