package k8s

import (
	"reflect"
	"strings"
	"testing"
)

func clearPodSettingsEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GC_K8S_NAMESPACE", "GC_K8S_IMAGE", "GC_K8S_CONTEXT", "GC_K8S_CPU_REQUEST",
		"GC_K8S_MEM_REQUEST", "GC_K8S_CPU_LIMIT", "GC_K8S_MEM_LIMIT", "GC_K8S_PREBAKED",
	} {
		t.Setenv(key, "")
	}
}

func TestPodSettingsPrecedence(t *testing.T) {
	configured := PodSettings{
		Namespace: "agents", Image: "registry.example/worker:1", Context: "lab",
		CPURequest: "250m", MemRequest: "512Mi", CPULimit: "3", MemLimit: "6Gi",
		StageExclude: []string{"node_modules"}, Prebaked: true,
	}

	t.Run("defaults", func(t *testing.T) {
		clearPodSettingsEnv(t)
		want := PodSettings{Namespace: "gc", CPURequest: "500m", MemRequest: "1Gi", CPULimit: "2", MemLimit: "4Gi"}
		if got := (PodSettings{}).withEnv(); !reflect.DeepEqual(got, want) {
			t.Errorf("withEnv() = %+v, want %+v", got, want)
		}
	})
	t.Run("config over defaults", func(t *testing.T) {
		clearPodSettingsEnv(t)
		if got := configured.withEnv(); !reflect.DeepEqual(got, configured) {
			t.Errorf("withEnv() = %+v, want %+v", got, configured)
		}
	})
	t.Run("env over config", func(t *testing.T) {
		clearPodSettingsEnv(t)
		t.Setenv("GC_K8S_IMAGE", "registry.example/worker:2")
		t.Setenv("GC_K8S_CONTEXT", "other")
		t.Setenv("GC_K8S_PREBAKED", "false")
		want := configured
		want.Image, want.Context, want.Prebaked = "registry.example/worker:2", "other", false
		if got := configured.withEnv(); !reflect.DeepEqual(got, want) {
			t.Errorf("withEnv() = %+v, want %+v", got, want)
		}
	})
}

// A mistake must fail when the provider is built, not at the first pod start.
func TestNewProviderRejectsInvalidStageExclude(t *testing.T) {
	clearPodSettingsEnv(t)
	_, err := NewProviderWithConfig(PodSettings{StageExclude: []string{"../other"}}, PodSecurityConfig{}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "stage_exclude") {
		t.Errorf("error = %v, want one that names stage_exclude", err)
	}
}
