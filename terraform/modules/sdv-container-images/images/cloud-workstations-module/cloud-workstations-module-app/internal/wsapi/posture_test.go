// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package wsapi

import (
	"strings"
	"testing"

	pb "cloud.google.com/go/workstations/apiv1/workstationspb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	wsv1alpha1 "cloud-workstations-module/api/v1alpha1"
)

func TestDesiredPostureDefaults(t *testing.T) {
	got := DesiredPosture(wsv1alpha1.WorkstationConfigSpec{})
	if !got.DisableSsh {
		t.Fatal("nil disableSsh must default to true")
	}
	if len(got.AllowedPorts) != 2 || got.AllowedPorts[0] != (wsv1alpha1.PortRange{First: 80, Last: 80}) || got.AllowedPorts[1] != (wsv1alpha1.PortRange{First: 1024, Last: 65535}) {
		t.Fatalf("default ports = %+v", got.AllowedPorts)
	}
	if len(got.EphemeralDirectories) != 0 {
		t.Fatalf("default ephemeral = %+v", got.EphemeralDirectories)
	}
}

func TestDesiredPostureKeepsExplicitFalseAndEmptyEphemeralFields(t *testing.T) {
	disabled := false
	readOnly := true
	got := DesiredPosture(wsv1alpha1.WorkstationConfigSpec{
		DisableSsh:   &disabled,
		AllowedPorts: []wsv1alpha1.PortRange{{First: 22, Last: 22}},
		EphemeralDirectories: []wsv1alpha1.EphemeralDirectory{{
			MountPath: "/tmp",
			GcePD:     &wsv1alpha1.EphemeralPersistentDisk{SourceSnapshot: "snap", ReadOnly: &readOnly},
		}},
	})
	if got.DisableSsh {
		t.Fatal("explicit false disableSsh was overwritten")
	}
	if got.EphemeralDirectories[0].DiskType != nil {
		t.Fatal("unset disk type must stay nil so the server default is not a diff")
	}
	if got.EphemeralDirectories[0].SourceSnapshot == nil || *got.EphemeralDirectories[0].SourceSnapshot != "snap" {
		t.Fatalf("source snapshot = %+v", got.EphemeralDirectories[0].SourceSnapshot)
	}
}

func TestBuildPostureUpdateRejectsKCCOwnedMask(t *testing.T) {
	err := ValidateUpdateMask(&fieldmaskpb.FieldMask{Paths: []string{"idle_timeout"}})
	if err == nil || !strings.Contains(err.Error(), "idle_timeout") {
		t.Fatalf("expected idle_timeout rejection, got %v", err)
	}
	err = ValidateUpdateMask(&fieldmaskpb.FieldMask{Paths: []string{"host.gce_instance.machine_type"}})
	if err == nil {
		t.Fatal("machine_type mask was accepted")
	}
}

func TestBuildAcceleratorUpdateCarriesOnlyAccelerators(t *testing.T) {
	for _, accels := range [][]wsv1alpha1.AcceleratorConfig{nil, {{Type: "nvidia-tesla-t4", Count: 1}}} {
		req, err := BuildAcceleratorUpdate("projects/p/locations/l/workstationClusters/c/workstationConfigs/cfg", "etag-1", accels)
		if err != nil {
			t.Fatal(err)
		}
		if got := req.GetUpdateMask().GetPaths(); len(got) != 1 || got[0] != MaskAccelerators {
			t.Fatalf("mask = %v", got)
		}
		cfg := req.GetWorkstationConfig()
		if cfg.GetEtag() != "etag-1" || len(cfg.GetAllowedPorts()) != 0 || len(cfg.GetEphemeralDirectories()) != 0 || cfg.GetHost().GetGceInstance().GetDisableSsh() {
			t.Fatalf("request carries non-accelerator fields: %+v", cfg)
		}
		if len(cfg.GetHost().GetGceInstance().GetAccelerators()) != len(accels) {
			t.Fatalf("accelerators = %+v", cfg.GetHost().GetGceInstance().GetAccelerators())
		}
	}
}

func TestBuildPostureUpdatePopulatesOnlyPostureFields(t *testing.T) {
	readOnly := false
	disk := "pd-balanced"
	req, err := BuildPostureUpdate("projects/p/locations/l/workstationClusters/c/workstationConfigs/cfg", "etag-1", Posture{
		DisableSsh:   true,
		AllowedPorts: []wsv1alpha1.PortRange{{First: 1024, Last: 65535}, {First: 80, Last: 80}},
		EphemeralDirectories: []EphemeralDirectory{{
			MountPath: "/tmp",
			DiskType:  &disk,
			ReadOnly:  &readOnly,
		}},
		Accelerators: []wsv1alpha1.AcceleratorConfig{{Type: "nvidia-tesla-t4", Count: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	gotMask := append([]string(nil), req.GetUpdateMask().GetPaths()...)
	wantMask := []string{MaskDisableSSH, MaskAllowedPorts, MaskEphemeralDirectories, MaskAccelerators}
	if strings.Join(gotMask, ",") != strings.Join(wantMask, ",") {
		t.Fatalf("mask = %v", gotMask)
	}
	cfg := req.GetWorkstationConfig()
	if cfg.GetEtag() != "etag-1" || !cfg.GetHost().GetGceInstance().GetDisableSsh() {
		t.Fatalf("config identity/posture = %s disable=%v", cfg.GetName(), cfg.GetHost().GetGceInstance().GetDisableSsh())
	}
	if cfg.GetAllowedPorts()[0].GetFirst() != 80 || cfg.GetAllowedPorts()[1].GetFirst() != 1024 {
		t.Fatalf("ports were not normalized: %+v", cfg.GetAllowedPorts())
	}
	for _, path := range populatedFieldPaths(cfg.ProtoReflect(), "") {
		if !posturePathAllowed(path) {
			t.Errorf("populated field %q is outside the posture allowlist", path)
		}
	}
	if accels := cfg.GetHost().GetGceInstance().GetAccelerators(); len(accels) != 1 || accels[0].GetType() != "nvidia-tesla-t4" || accels[0].GetCount() != 1 {
		t.Fatalf("accelerators = %+v", accels)
	}
	if cfg.GetIdleTimeout() != nil || cfg.GetContainer() != nil || cfg.GetHost().GetGceInstance().GetMachineType() != "" {
		t.Fatal("KCC-owned fields were populated on the update")
	}
}

func TestPostureMatchesIgnoresServerDiskDefaultAndPortOrder(t *testing.T) {
	live := &pb.WorkstationConfig{
		Host: &pb.WorkstationConfig_Host{Config: &pb.WorkstationConfig_Host_GceInstance_{
			GceInstance: &pb.WorkstationConfig_Host_GceInstance{DisableSsh: true},
		}},
		AllowedPorts: []*pb.WorkstationConfig_PortRange{{First: 1024, Last: 65535}, {First: 80, Last: 80}},
		EphemeralDirectories: []*pb.WorkstationConfig_EphemeralDirectory{{
			MountPath: "/tmp",
			DirectoryType: &pb.WorkstationConfig_EphemeralDirectory_GcePd{GcePd: &pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk{
				DiskType: "pd-standard",
			}},
		}},
	}
	desired := DesiredPosture(wsv1alpha1.WorkstationConfigSpec{
		AllowedPorts:         []wsv1alpha1.PortRange{{First: 80, Last: 80}, {First: 1024, Last: 65535}},
		EphemeralDirectories: []wsv1alpha1.EphemeralDirectory{{MountPath: "/tmp"}},
	})
	if !PostureMatches(live, desired) {
		t.Fatal("server disk default and port order were treated as drift")
	}
	desired.EphemeralDirectories[0].DiskType = proto.String("pd-ssd")
	if PostureMatches(live, desired) {
		t.Fatal("explicit disk type mismatch was ignored")
	}
}

func TestPostureMatchesAcceleratorDrift(t *testing.T) {
	gpu := &pb.WorkstationConfig_Host_GceInstance_Accelerator{Type: "nvidia-tesla-t4", Count: 1}
	live := func(accels ...*pb.WorkstationConfig_Host_GceInstance_Accelerator) *pb.WorkstationConfig {
		return &pb.WorkstationConfig{
			Host: &pb.WorkstationConfig_Host{Config: &pb.WorkstationConfig_Host_GceInstance_{
				GceInstance: &pb.WorkstationConfig_Host_GceInstance{DisableSsh: true, Accelerators: accels},
			}},
			AllowedPorts: []*pb.WorkstationConfig_PortRange{{First: 80, Last: 80}, {First: 1024, Last: 65535}},
		}
	}
	withGPU := DesiredPosture(wsv1alpha1.WorkstationConfigSpec{Host: &wsv1alpha1.HostConfig{
		GceInstance: &wsv1alpha1.GceInstanceConfig{Accelerators: []wsv1alpha1.AcceleratorConfig{{Type: "nvidia-tesla-t4", Count: 1}}},
	}})
	noGPU := DesiredPosture(wsv1alpha1.WorkstationConfigSpec{})

	if !PostureMatches(live(gpu), withGPU) || !PostureMatches(live(), noGPU) {
		t.Fatal("matching accelerators were treated as drift")
	}
	if PostureMatches(live(), withGPU) {
		t.Fatal("missing GPU was not reported as drift")
	}
	if PostureMatches(live(gpu), noGPU) {
		t.Fatal("GPU that should be removed was not reported as drift")
	}
}

func TestPostureMatchesClearedEphemeralFieldsAreDrift(t *testing.T) {
	desired := DesiredPosture(wsv1alpha1.WorkstationConfigSpec{
		EphemeralDirectories: []wsv1alpha1.EphemeralDirectory{{MountPath: "/tmp"}},
	})
	base := &pb.WorkstationConfig{
		Host: &pb.WorkstationConfig_Host{Config: &pb.WorkstationConfig_Host_GceInstance_{
			GceInstance: &pb.WorkstationConfig_Host_GceInstance{DisableSsh: true},
		}},
		AllowedPorts: []*pb.WorkstationConfig_PortRange{{First: 80, Last: 80}, {First: 1024, Last: 65535}},
	}
	cases := []struct {
		name string
		disk *pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk
	}{
		{name: "snapshot", disk: &pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk{DiskType: "pd-standard", SourceSnapshot: "snap"}},
		{name: "source image", disk: &pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk{DiskType: "pd-standard", SourceImage: "image"}},
		{name: "non-default disk type", disk: &pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk{DiskType: "pd-ssd"}},
		{name: "read only", disk: &pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk{DiskType: "pd-standard", ReadOnly: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			live := proto.Clone(base).(*pb.WorkstationConfig)
			live.EphemeralDirectories = []*pb.WorkstationConfig_EphemeralDirectory{{
				MountPath:     "/tmp",
				DirectoryType: &pb.WorkstationConfig_EphemeralDirectory_GcePd{GcePd: tc.disk},
			}}
			if PostureMatches(live, desired) {
				t.Fatal("cleared ephemeral field was treated as in sync")
			}
		})
	}
}

func TestBuildPostureUpdateAlwaysAttachesGcePdForClearedDirectory(t *testing.T) {
	req, err := BuildPostureUpdate("projects/p/locations/l/workstationClusters/c/workstationConfigs/cfg", "etag-1", Posture{
		DisableSsh:           true,
		EphemeralDirectories: []EphemeralDirectory{{MountPath: "/tmp"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	dirs := req.GetWorkstationConfig().GetEphemeralDirectories()
	if len(dirs) != 1 {
		t.Fatalf("ephemeral directories = %+v", dirs)
	}
	disk := dirs[0].GetGcePd()
	if disk == nil {
		t.Fatal("GcePd was omitted for a directory with no override fields set; the update must still send an explicit empty-fields payload")
	}
	if disk.GetDiskType() != "" || disk.GetSourceSnapshot() != "" || disk.GetSourceImage() != "" || disk.GetReadOnly() {
		t.Fatalf("unexpected non-zero disk fields: %+v", disk)
	}
}

func TestPostureMatchesRejectsDuplicateDesiredMountPath(t *testing.T) {
	disk := "pd-ssd"
	desired := Posture{
		DisableSsh: true,
		EphemeralDirectories: []EphemeralDirectory{
			{MountPath: "/tmp", DiskType: &disk},
			{MountPath: "/tmp"},
		},
	}
	live := &pb.WorkstationConfig{
		Host: &pb.WorkstationConfig_Host{Config: &pb.WorkstationConfig_Host_GceInstance_{
			GceInstance: &pb.WorkstationConfig_Host_GceInstance{DisableSsh: true},
		}},
		EphemeralDirectories: []*pb.WorkstationConfig_EphemeralDirectory{{
			MountPath: "/tmp",
			DirectoryType: &pb.WorkstationConfig_EphemeralDirectory_GcePd{GcePd: &pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk{
				DiskType: "pd-ssd",
			}},
		}},
	}
	// len(live) != len(desired) already catches this (1 vs 2), so pad live to the same length with a
	// second mountPath to isolate the duplicate-desired-mountPath check itself.
	live.EphemeralDirectories = append(live.EphemeralDirectories, &pb.WorkstationConfig_EphemeralDirectory{
		MountPath: "/other",
		DirectoryType: &pb.WorkstationConfig_EphemeralDirectory_GcePd{GcePd: &pb.WorkstationConfig_EphemeralDirectory_GcePersistentDisk{
			DiskType: "pd-standard",
		}},
	})
	if PostureMatches(live, desired) {
		t.Fatal("duplicate mountPath entries in desired must never be reported as matching")
	}
}

func posturePathAllowed(path string) bool {
	switch path {
	case "name", "etag", "host", "host.gce_instance", "host.gce_instance.disable_ssh", "host.gce_instance.accelerators", "allowed_ports", "ephemeral_directories":
		return true
	default:
		return false
	}
}

func populatedFieldPaths(msg protoreflect.Message, prefix string) []string {
	var out []string
	msg.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		path := string(fd.Name())
		if prefix != "" {
			path = prefix + "." + path
		}
		out = append(out, path)
		if fd.Kind() == protoreflect.MessageKind && !fd.IsList() && !fd.IsMap() {
			out = append(out, populatedFieldPaths(v.Message(), path)...)
		}
		return true
	})
	return out
}
