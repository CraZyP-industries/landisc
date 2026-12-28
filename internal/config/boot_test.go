package config

import "testing"

func TestRetroNASLookupFallback(t *testing.T) {
	t.Setenv("RETRONAS_AI_LOOKUP_ENABLED", "1")
	t.Setenv("RETRONAS_SEARXNG_URL", "http://searx.example/searx")
	t.Setenv("RETRONAS_LLM_URL", "http://llm.example/v1")
	t.Setenv("RETRONAS_LLM_API_KEY", "retro-key")
	t.Setenv("RETRONAS_LLM_MODEL", "retro-model")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Boot.Lookup.Enabled {
		t.Fatal("lookup should be enabled by RetroNAS env")
	}
	if cfg.Boot.Lookup.SearxngURL != "http://searx.example/searx" || cfg.Boot.Lookup.LLMURL != "http://llm.example/v1" || cfg.Boot.Lookup.LLMAPIKey != "retro-key" || cfg.Boot.Lookup.LLMModel != "retro-model" {
		t.Fatalf("lookup = %+v", cfg.Boot.Lookup)
	}
	names := cfg.SlotNames()
	if names[len(names)-1] != "install" {
		t.Fatalf("slots = %v", names)
	}
}

func TestLandiscBootEnvOverridesRetroNAS(t *testing.T) {
	t.Setenv("RETRONAS_AI_LOOKUP_ENABLED", "1")
	t.Setenv("RETRONAS_LLM_URL", "http://retro.example/v1")
	t.Setenv("LANDISC_BOOT_LLM_URL", "http://landisc.example/v1")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Boot.Lookup.LLMURL != "http://landisc.example/v1" {
		t.Fatalf("llm url = %q", cfg.Boot.Lookup.LLMURL)
	}
}
