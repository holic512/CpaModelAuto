package main

import (
	"encoding/json"
	"testing"

	"cpa-model-auto/internal/modelauto"
)

func TestStaticModelAndRouteRegistration(t *testing.T) {
	setTestConfig(t, readyTestConfig(t.TempDir()))
	registered := registration()
	if registered.Metadata.Name == "" || registered.Metadata.Version == "" || registered.Metadata.Author == "" || registered.Metadata.GitHubRepository == "" {
		t.Fatalf("registration metadata is incomplete: %#v", registered.Metadata)
	}
	if registered.Metadata.Name != "智能模型自动路由" {
		t.Fatalf("registration metadata name = %q", registered.Metadata.Name)
	}
	if len(registered.Metadata.ConfigFields) == 0 || registered.Metadata.ConfigFields[0].Description == "" {
		t.Fatalf("registration config fields are incomplete: %#v", registered.Metadata.ConfigFields)
	}
	models := staticModels()
	if len(models.Models) != 1 || models.Models[0].ID != "auto" {
		t.Fatalf("staticModels() = %#v, want auto", models)
	}
	if models.Models[0].DisplayName != "自动智能选模" {
		t.Fatalf("auto display name = %q", models.Models[0].DisplayName)
	}
	raw, err := json.Marshal(rpcModelRouteRequest{SourceFormat: "openai", RequestedModel: "auto(high)"})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	responseRaw, err := routeModel(raw)
	if err != nil {
		t.Fatalf("routeModel() error = %v", err)
	}
	var env envelope
	if err = json.Unmarshal(responseRaw, &env); err != nil {
		t.Fatalf("Unmarshal envelope error = %v", err)
	}
	var response modelRouteResponse
	if err = json.Unmarshal(env.Result, &response); err != nil {
		t.Fatalf("Unmarshal route response error = %v", err)
	}
	if !response.Handled || response.TargetKind != "self" {
		t.Fatalf("route response = %#v", response)
	}
}

func readyTestConfig(trainingDir string) modelauto.Config {
	cfg := modelauto.DefaultConfig()
	cfg.Enabled = true
	cfg.ClassifierModel = "classifier-model"
	cfg.SimpleModel = "simple-model"
	cfg.StandardModel = "standard-model"
	cfg.ComplexModel = "complex-model"
	cfg.SimpleSupportsVision = false
	cfg.StandardSupportsVision = true
	cfg.ComplexSupportsVision = true
	cfg.TrainingDir = trainingDir
	cfg.TrainingEnabled = false
	cfg.EmitDecisionHeaders = true
	return cfg
}

func setTestConfig(t *testing.T, cfg modelauto.Config) {
	t.Helper()
	previous := currentConfig()
	configValue.Store(cfg)
	t.Cleanup(func() { configValue.Store(previous) })
}
