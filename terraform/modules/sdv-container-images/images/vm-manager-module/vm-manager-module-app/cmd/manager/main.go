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

package main

import (
	"errors"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	vmv1alpha1 "vm-manager-module/api/v1alpha1"
	"vm-manager-module/internal/controller"
)

func main() {
	ctrl.SetLogger(zap.New(zap.UseDevMode(false)))
	setupLog := ctrl.Log.WithName("setup")
	fatal := func(msg string, err error) {
		setupLog.Error(err, msg)
		os.Exit(1)
	}

	// The controller works in its own namespace only: its Roles, its cache and its leader election Lease.
	namespace := os.Getenv("POD_NAMESPACE")
	if namespace == "" {
		fatal("configuration", errors.New("POD_NAMESPACE is required"))
	}

	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(vmv1alpha1.AddToScheme(scheme))

	cfg, err := ctrl.GetConfig()
	if err != nil {
		fatal("kubeconfig", err)
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                  scheme,
		Cache:                   cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
		Metrics:                 metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress:  ":8080",
		LeaderElection:          true,
		LeaderElectionID:        "vm-manager-module.vmmanager.horizon-sdv.io",
		LeaderElectionNamespace: namespace,
		// Safe because the process exits as soon as the manager stops. The next Pod then takes over at once.
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		fatal("manager", err)
	}

	if err := (&controller.VMManagerConfigReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr); err != nil {
		fatal("VMManagerConfig controller", err)
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		fatal("healthz check", err)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		fatal("readyz check", err)
	}

	setupLog.Info("starting", "namespace", namespace)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		fatal("manager stopped", err)
	}
}
