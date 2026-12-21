package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func continueTestYAMLRoot(t *testing.T, out []byte) map[string]any {
	t.Helper()
	var root map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(out))
	if err := dec.Decode(&root); err != nil {
		t.Fatalf("output is not valid YAML: %v", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("output is not a single YAML document")
	}
	return root
}

func continueTestYAMLModels(t *testing.T, out []byte) []map[string]any {
	t.Helper()
	root := continueTestYAMLRoot(t, out)
	raw, ok := root["models"]
	if !ok {
		t.Fatalf("missing models in YAML output")
	}
	list, ok := raw.([]any)
	if !ok {
		t.Fatalf("models is not a sequence")
	}
	items := make([]map[string]any, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("model item is not a mapping")
		}
		items = append(items, m)
	}
	return items
}

func TestContinueFreshYAMLMetadata(t *testing.T) {
	out, err := mergeContinue(nil, false, []string{"model-a", "model-b"}, "secret-key")
	if err != nil {
		t.Fatalf("fresh merge failed: %v", err)
	}
	for _, field := range []string{"name: Raytone Edge\n", "version: 1.0.0\n", "schema: v1\n", "models:\n"} {
		if !strings.Contains(string(out), field) {
			t.Fatalf("fresh YAML missing %q", field)
		}
	}
	if strings.Count(string(out), "apiBase: '"+continueAPIBase+"'") != 2 {
		t.Fatalf("fresh YAML does not contain two fixed apiBase values")
	}
	if strings.Contains(string(out), "secret-key") == false {
		t.Fatalf("fresh YAML missing key")
	}
	items := continueTestYAMLModels(t, out)
	if len(items) != 2 || items[0]["name"] != "Raytone - model-a" || items[1]["model"] != "model-b" {
		t.Fatalf("unexpected fresh YAML models: %#v", items)
	}
	crlfOut, err := mergeContinue([]byte("\r\n  \r\n"), false, []string{"model-a"}, "secret-key")
	if err != nil {
		t.Fatalf("fresh CRLF merge failed: %v", err)
	}
	if !strings.Contains(string(crlfOut), "\r\n") || strings.Contains(strings.ReplaceAll(string(crlfOut), "\r\n", ""), "\n") {
		t.Fatalf("fresh CRLF output did not use CRLF consistently")
	}
	commentOut, err := mergeContinue([]byte("# just a comment\n"), false, []string{"model-a"}, "secret-key")
	if err != nil {
		t.Fatalf("comment-only merge failed: %v", err)
	}
	if !strings.HasPrefix(string(commentOut), "# just a comment\nname: Raytone Edge\n") {
		t.Fatalf("comment-only fresh YAML lost comment or metadata")
	}
}

func TestContinueJSONPreservesBigIntegersOrderAndPersonalModels(t *testing.T) {
	original := []byte("{\n  \"theme\": \"dark\",\n  \"big\": 123456789012345678901234567890,\n  \"models\": [\n    {\n      \"title\": \"Personal\",\n      \"provider\": \"openai\",\n      \"model\": \"mine\",\n      \"apiBase\": \"" + continueAPIBase + "\",\n      \"apiKey\": \"personal\",\n      \"extra\": 18446744073709551615\n    }\n  ],\n  \"limit\": 9007199254740993123456789\n}\n")
	out, err := mergeContinue(original, true, []string{"model-a", "model-b"}, "new'key")
	if err != nil {
		t.Fatalf("JSON merge failed: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "123456789012345678901234567890") || !strings.Contains(text, "18446744073709551615") || !strings.Contains(text, "9007199254740993123456789") {
		t.Fatalf("big integer was not preserved: %s", text)
	}
	var parsed map[string]any
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}
	if parsed["theme"] != "dark" || parsed["big"] != json.Number("123456789012345678901234567890") || parsed["limit"] != json.Number("9007199254740993123456789") {
		t.Fatalf("unexpected JSON fields: %#v", parsed)
	}
	models := parsed["models"].([]any)
	if len(models) != 3 {
		t.Fatalf("expected two added models and one personal model")
	}
	personal := models[0].(map[string]any)
	if personal["apiKey"] != "personal" || personal["title"] != "Personal" || personal["model"] != "mine" {
		t.Fatalf("personal JSON model changed: %#v", personal)
	}
	added := models[1].(map[string]any)
	if added["title"] != "Raytone - model-a" || added["provider"] != "openai" || added["model"] != "model-a" || added["apiBase"] != continueAPIBase || added["apiKey"] != "new'key" {
		t.Fatalf("unexpected added JSON model: %#v", added)
	}
	again, err := mergeContinue(out, true, []string{"model-a", "model-b"}, "new'key")
	if err != nil {
		t.Fatalf("second JSON merge failed: %v", err)
	}
	if !bytes.Equal(out, again) {
		t.Fatalf("JSON merge is not byte idempotent")
	}
	changed, err := mergeContinue(out, true, []string{"model-c"}, "new'key")
	if err != nil {
		t.Fatalf("JSON model change failed: %v", err)
	}
	changedModels := continueTestJSONModels(t, changed)
	if len(changedModels) != 2 || changedModels[0]["title"] != "Personal" || changedModels[1]["model"] != "model-c" {
		t.Fatalf("JSON model change produced wrong models: %#v", changedModels)
	}
	if strings.Contains(string(changed), "model-a") || strings.Contains(string(changed), "model-b") {
		t.Fatalf("old tool models were not removed from JSON")
	}
}

func continueTestJSONModels(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}
	raw, ok := root["models"].([]any)
	if !ok {
		t.Fatalf("models is not an array")
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("model item is not an object")
		}
		out = append(out, m)
	}
	return out
}

func TestContinueJSONOwnershipRequiresAllMarkers(t *testing.T) {
	prefix := continueModelPrefix
	for _, providerGood := range []bool{true, false} {
		for _, urlGood := range []bool{true, false} {
			for _, modelPresent := range []bool{true, false} {
				for titleState := range 3 {
					for nameState := range 3 {
						model := "x"
						title := ""
						name := ""
						if modelPresent {
							model = "x"
						} else {
							model = ""
						}
						if titleState == 1 {
							title = prefix + "x"
						} else if titleState == 2 {
							title = "Other"
						}
						if nameState == 1 {
							name = prefix + "x"
						} else if nameState == 2 {
							name = "Other"
						}
						provider := "openai"
						if !providerGood {
							provider = "anthropic"
						}
						apiBase := continueAPIBase
						if !urlGood {
							apiBase = "https://other.example/v1"
						}
						parts := []string{
							`"title": "` + title + `"`,
							`"provider": "` + provider + `"`,
						}
						if modelPresent {
							parts = append(parts, `"model": "`+model+`"`)
						}
						parts = append(parts, `"apiBase": "`+apiBase+`"`, `"apiKey": "personal"`)
						if titleState == 0 {
							parts = parts[1:]
						}
						if nameState != 0 {
							parts = append(parts, `"name": "`+name+`"`)
						}
						item := "{" + strings.Join(parts, ", ") + "}"
						original := []byte(`{"models": [` + item + `]}`)
						out, err := mergeContinue(original, true, []string{"new-model"}, "k")
						if err != nil {
							t.Fatalf("JSON merge failed: %v", err)
						}
						models := continueTestJSONModels(t, out)
						owned := providerGood && urlGood && modelPresent && (titleState == 1 || nameState == 1) && titleState != 2 && nameState != 2
						expectedLen := 2
						if owned {
							expectedLen = 1
						}
						if len(models) != expectedLen {
							t.Fatalf("ownership mismatch provider=%v url=%v model=%v title=%d name=%d owned=%v output=%s", providerGood, urlGood, modelPresent, titleState, nameState, owned, out)
						}
						if !owned && models[0]["apiKey"] != "personal" {
							t.Fatalf("personal model was altered")
						}
					}
				}
			}
		}
	}
}

func TestContinueYAMLPreservesFormattingCommentsOrderAndPersonalEntries(t *testing.T) {
	original := "# keep top comment\n" +
		"name: My Config\n" +
		"version: 1.0.0\n" +
		"schema: v1\n" +
		"models:\n" +
		"  - name: Corp Keep\n" +
		"    provider: openai\n" +
		"    model: keep\n" +
		"    apiBase: https://corp.example/v1\n" +
		"    apiKey: secret-corp\n" +
		"  - name: Personal Same Endpoint\n" +
		"    provider: openai\n" +
		"    model: mine\n" +
		"    apiBase: " + continueAPIBase + "\n" +
		"    apiKey: personal\n" +
		"  - name: 'Raytone - old'\n" +
		"    provider: openai\n" +
		"    model: old\n" +
		"    apiBase: '" + continueAPIBase + "'\n" +
		"    apiKey: old-key\n" +
		"# keep tail comment\n"
	out, err := mergeContinue([]byte(original), false, []string{"gpt-4o", "claude-sonnet"}, "p'w")
	if err != nil {
		t.Fatalf("YAML merge failed: %v", err)
	}
	text := string(out)
	top := strings.Index(text, "# keep top comment")
	corp := strings.Index(text, "Corp Keep")
	personal := strings.Index(text, "Personal Same Endpoint")
	tail := strings.Index(text, "# keep tail comment")
	firstGenerated := strings.Index(text, "model: 'gpt-4o'")
	secondGenerated := strings.Index(text, "model: 'claude-sonnet'")
	if top < 0 || corp < 0 || personal < 0 || tail < 0 || firstGenerated < 0 || secondGenerated < 0 {
		t.Fatalf("missing preserved or generated content: %s", text)
	}
	if !(top < corp && corp < personal && personal < firstGenerated && firstGenerated < secondGenerated && secondGenerated < tail) {
		t.Fatalf("order or comments were not preserved: %s", text)
	}
	if strings.Contains(text, "model: old") {
		t.Fatalf("old tool model was not removed")
	}
	if strings.Contains(text, "old-key") {
		t.Fatalf("old tool model key was not removed")
	}
	if !strings.Contains(text, "apiKey: 'p''w'") {
		t.Fatalf("password was not YAML single-quote escaped")
	}
	personalBlock := "  - name: Personal Same Endpoint\n    provider: openai\n    model: mine\n    apiBase: " + continueAPIBase + "\n    apiKey: personal\n"
	if !strings.Contains(text, personalBlock) {
		t.Fatalf("personal entry bytes changed")
	}
	models := continueTestYAMLModels(t, out)
	if len(models) != 4 || models[0]["name"] != "Corp Keep" || models[1]["name"] != "Personal Same Endpoint" || models[2]["model"] != "gpt-4o" || models[3]["model"] != "claude-sonnet" {
		t.Fatalf("unexpected YAML models: %#v", models)
	}
	if models[2]["apiBase"] != continueAPIBase || models[2]["apiKey"] != "p'w" {
		t.Fatalf("unexpected generated YAML fields: %#v", models[2])
	}
	again, err := mergeContinue(out, false, []string{"gpt-4o", "claude-sonnet"}, "p'w")
	if err != nil {
		t.Fatalf("second YAML merge failed: %v", err)
	}
	if !bytes.Equal(out, again) {
		t.Fatalf("YAML merge is not byte idempotent")
	}
	changed, err := mergeContinue(out, false, []string{"new-model"}, "p'w")
	if err != nil {
		t.Fatalf("YAML model change failed: %v", err)
	}
	changedText := string(changed)
	if strings.Contains(changedText, "gpt-4o") || strings.Contains(changedText, "claude-sonnet") {
		t.Fatalf("old YAML tool models were not removed")
	}
	if !strings.Contains(changedText, personalBlock) || !strings.Contains(changedText, "Corp Keep") || strings.Count(changedText, "apiBase: '"+continueAPIBase+"'") != 1 {
		t.Fatalf("YAML model change damaged personal entries: %s", changedText)
	}
	changedAgain, err := mergeContinue(changed, false, []string{"new-model"}, "p'w")
	if err != nil {
		t.Fatalf("changed YAML second merge failed: %v", err)
	}
	if !bytes.Equal(changed, changedAgain) {
		t.Fatalf("changed YAML merge is not byte idempotent")
	}
}

func TestContinueYAMLFreshInlineMissingAndCRLF(t *testing.T) {
	crlf := strings.ReplaceAll("# top\nmodels:\n  - name: Corp\n    provider: openai\n    model: keep\n    apiBase: https://corp.example/v1\n# tail\n", "\n", "\r\n")
	out, err := mergeContinue([]byte(crlf), false, []string{"m1"}, "key")
	if err != nil {
		t.Fatalf("CRLF merge failed: %v", err)
	}
	if !strings.Contains(string(out), "\r\n# tail\r\n") || strings.Contains(strings.ReplaceAll(string(out), "\r\n", ""), "\n") {
		t.Fatalf("CRLF line endings were not preserved")
	}
	if !strings.Contains(string(out), "  - name: 'Raytone - m1'\r\n") {
		t.Fatalf("CRLF default indentation not used")
	}
	again, err := mergeContinue(out, false, []string{"m1"}, "key")
	if err != nil || !bytes.Equal(out, again) {
		t.Fatalf("CRLF merge is not idempotent")
	}
	indented := "models:\n    - name: Corp\n      provider: openai\n      model: keep\n      apiBase: https://corp.example/v1\n"
	indentedOut, err := mergeContinue([]byte(indented), false, []string{"m1"}, "key")
	if err != nil {
		t.Fatalf("indented merge failed: %v", err)
	}
	if !strings.Contains(string(indentedOut), "    - name: 'Raytone - m1'") || !strings.Contains(string(indentedOut), "      provider: openai") {
		t.Fatalf("existing indentation was not reused: %s", indentedOut)
	}
	emptyFlow := "name: X\nversion: 1.0.0\nschema: v1\nmodels: [] # empty here\nother: 1\n"
	emptyOut, err := mergeContinue([]byte(emptyFlow), false, []string{"m1"}, "key")
	if err != nil {
		t.Fatalf("empty flow merge failed: %v", err)
	}
	if !strings.Contains(string(emptyOut), "models: # empty here\n") || !strings.Contains(string(emptyOut), "other: 1\n") {
		t.Fatalf("empty flow comment or next key lost: %s", emptyOut)
	}
	if len(continueTestYAMLModels(t, emptyOut)) != 1 {
		t.Fatalf("empty flow did not receive model")
	}
	emptyAgain, err := mergeContinue(emptyOut, false, []string{"m1"}, "key")
	if err != nil || !bytes.Equal(emptyOut, emptyAgain) {
		t.Fatalf("empty flow merge is not idempotent")
	}
	missing := "name: Existing\nversion: 1.0.0\nschema: v1\nother: keep\n"
	missingOut, err := mergeContinue([]byte(missing), false, []string{"m1"}, "key")
	if err != nil {
		t.Fatalf("missing models merge failed: %v", err)
	}
	if !strings.Contains(string(missingOut), "other: keep\n") || len(continueTestYAMLModels(t, missingOut)) != 1 {
		t.Fatalf("missing models merge lost content: %s", missingOut)
	}
	quotedKey := "\"models\":\n  - name: Corp\n    provider: openai\n    model: keep\n    apiBase: https://corp.example/v1\n"
	quotedOut, err := mergeContinue([]byte(quotedKey), false, []string{"m1"}, "key")
	if err != nil || len(continueTestYAMLModels(t, quotedOut)) != 2 {
		t.Fatalf("quoted root key merge failed")
	}
}

func TestContinueYAMLCounterexampleInvariants(t *testing.T) {
	sources := []string{
		"name: Personal\n...\n",
		"name: Personal\n...\n# tail\n",
		"---\nname: Personal\n...\n",
		"---\n...\n",
		"models:\n  []\n",
		"models:\n- name: User\n  model: other\nx: y\n",
		"models: []\n...\n",
		"models: [] # empty here\n...\n",
		"models:\n...\n",
		"name: model\nmodels:\n  - name: Private\n    model: other\n...\n",
		"name: model\nmodels:\n  - name: Private\n    model: other\n...\n# tail\n",
		"script: |\n  echo hi\n  ...\n",
	}
	for _, src := range sources {
		input := []byte(src)
		before := append([]byte(nil), input...)
		out, err := mergeContinue(input, false, []string{"demo"}, "synthetic")
		if !bytes.Equal(input, before) {
			t.Fatalf("input was modified for %q", src)
		}
		if err != nil {
			if out != nil {
				t.Fatalf("error returned partial output for %q", src)
			}
			continue
		}
		models := continueTestYAMLModels(t, out)
		if len(models) == 0 {
			t.Fatalf("models missing for %q: %q", src, out)
		}
		last := models[len(models)-1]
		if last["model"] != "demo" || last["apiKey"] != "synthetic" || last["apiBase"] != continueAPIBase {
			t.Fatalf("generated model missing for %q: %#v", src, models)
		}
		again, err := mergeContinue(out, false, []string{"demo"}, "synthetic")
		if err != nil {
			t.Fatalf("second merge failed for %q: %v", src, err)
		}
		if !bytes.Equal(out, again) {
			t.Fatalf("not byte idempotent for %q: %q vs %q", src, out, again)
		}
	}
}

func TestContinueYAMLItemOwnershipRequiresAllMarkers(t *testing.T) {
	prefix := continueModelPrefix
	for _, providerGood := range []bool{true, false} {
		for _, urlGood := range []bool{true, false} {
			for _, modelPresent := range []bool{true, false} {
				for nameState := range 3 {
					for titleState := range 3 {
						provider := "openai"
						if !providerGood {
							provider = "anthropic"
						}
						apiBase := continueAPIBase
						if !urlGood {
							apiBase = "https://other.example/v1"
						}
						var b strings.Builder
						b.WriteString("models:\n  - provider: " + provider + "\n")
						if modelPresent {
							b.WriteString("    model: x\n")
						}
						b.WriteString("    apiBase: " + apiBase + "\n    apiKey: personal\n")
						if nameState == 1 {
							b.WriteString("    name: '" + prefix + "x'\n")
						} else if nameState == 2 {
							b.WriteString("    name: Other\n")
						}
						if titleState == 1 {
							b.WriteString("    title: '" + prefix + "x'\n")
						} else if titleState == 2 {
							b.WriteString("    title: Other\n")
						}
						out, err := mergeContinue([]byte(b.String()), false, []string{"new-model"}, "k")
						if err != nil {
							t.Fatalf("YAML merge failed: %v", err)
						}
						models := continueTestYAMLModels(t, out)
						owned := providerGood && urlGood && modelPresent && (nameState == 1 || titleState == 1) && nameState != 2 && titleState != 2
						expectedLen := 2
						if owned {
							expectedLen = 1
						}
						if len(models) != expectedLen {
							t.Fatalf("YAML ownership mismatch provider=%v url=%v model=%v name=%d title=%d owned=%v input=%s output=%s", providerGood, urlGood, modelPresent, nameState, titleState, owned, b.String(), out)
						}
					}
				}
			}
		}
	}
}

func TestContinueErrorsNeverLeakInputOrKey(t *testing.T) {
	secret := "TOP_SECRET_VALUE_98765"
	key := "KEY_SECRET_12345"
	jsonInputs := [][]byte{
		[]byte(`{"apiKey":"` + secret + `"`),
		[]byte(`["` + secret + `"]`),
		[]byte(`{"models": {"x": "` + secret + `"}}`),
		[]byte(`{"a": 1, "a": 2, "secret": "` + secret + `"}`),
		[]byte(`{"a": "` + secret + `"} trailing`),
		[]byte(`not json ` + secret),
	}
	for _, input := range jsonInputs {
		out, err := mergeContinue(input, true, []string{"m1"}, key)
		if err == nil {
			t.Fatalf("expected JSON error for input")
		}
		if out != nil {
			t.Fatalf("error returned partial output")
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), key) || strings.Contains(err.Error(), string(input)) {
			t.Fatalf("JSON error leaked sensitive input: %v", err)
		}
	}
	yamlInputs := [][]byte{
		[]byte("- name: " + secret + "\n"),
		[]byte("{models: []}\n"),
		[]byte("models:\n  - name: " + secret + "\nmodels:\n  - name: other\n"),
		[]byte("models:\n  - &anchor\n    name: " + secret + "\n"),
		[]byte("models: [" + secret + "]\n"),
		[]byte("models: {" + secret + ": 1}\n"),
		[]byte("models:\n  - name: " + secret + "\n---\nother: 1\n"),
		[]byte("models: " + secret + "\n"),
		[]byte("models:\n  - name: " + secret + "\n    provider: openai\n    model: x\n    apiBase: " + continueAPIBase + "\n\tbad: 1\n"),
	}
	for _, input := range yamlInputs {
		out, err := mergeContinue(input, false, []string{"m1"}, key)
		if err == nil {
			t.Fatalf("expected YAML error for input %q", input)
		}
		if out != nil {
			t.Fatalf("error returned partial output")
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), key) || strings.Contains(err.Error(), string(input)) {
			t.Fatalf("YAML error leaked sensitive input: %v", err)
		}
	}
	if _, err := mergeContinue([]byte("{}"), true, nil, key); err == nil {
		t.Fatalf("expected error for empty model list")
	}
	for _, invalid := range [][]byte{[]byte("{\"x\":\"" + secret + "\xff\"}"), []byte("models:\n  - name: " + secret + "\xff\n")} {
		if _, err := mergeContinue(invalid, invalid[0] == '{', []string{"m1"}, key); err == nil {
			t.Fatalf("expected invalid UTF-8 error")
		} else if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), key) {
			t.Fatalf("UTF-8 error leaked sensitive input: %v", err)
		}
	}
}

func TestContinueIdempotenceAndPreservationProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261221, 20261222))
	modelPool := []string{"model-a", "local/custom", "vendor/model-1", "模型/@+"}
	keyPool := []string{"personal", "p'w", "密钥-42", "quote\"and\\slash"}
	commentPool := []string{"# top comment", "# middle note", "# tail comment"}
	for round := range 60 {
		key := keyPool[rng.IntN(len(keyPool))]
		personalCount := rng.IntN(4)
		personalNames := make([]string, 0, personalCount)
		personalModels := make([]string, 0, personalCount)
		var personalJSON strings.Builder
		var personalYAML strings.Builder
		for i := range personalCount {
			name := "Personal " + strconv.Itoa(round) + "-" + strconv.Itoa(i)
			model := "personal-" + strconv.Itoa(round) + "-" + strconv.Itoa(i)
			personalNames = append(personalNames, name)
			personalModels = append(personalModels, model)
			if i > 0 {
				personalJSON.WriteString(",")
			}
			personalJSON.WriteString(`{"title":"` + name + `","provider":"openai","model":"` + model + `","apiBase":"` + continueAPIBase + `","apiKey":"personal","n":` + strconv.FormatInt(rng.Int64(), 10) + `}`)
			personalYAML.WriteString("  - name: " + name + "\n    provider: openai\n    model: " + model + "\n    apiBase: " + continueAPIBase + "\n    apiKey: personal\n")
		}
		oldModel := "old-tool-" + strconv.Itoa(round)
		if personalJSON.Len() > 0 {
			personalJSON.WriteString(",")
		}
		personalJSON.WriteString(`{"title":"Raytone - ` + oldModel + `","provider":"openai","model":"` + oldModel + `","apiBase":"` + continueAPIBase + `","apiKey":"old"}`)
		originalJSON := []byte(`{"theme":"dark","models":[` + personalJSON.String() + `]}`)
		modelCount := 1 + rng.IntN(3)
		modelsA := make([]string, 0, modelCount)
		for range modelCount {
			modelsA = append(modelsA, modelPool[rng.IntN(len(modelPool))])
		}
		outJSON, err := mergeContinue(originalJSON, true, modelsA, key)
		if err != nil {
			t.Fatalf("round %d JSON merge failed: %v", round, err)
		}
		if strings.Contains(string(outJSON), oldModel) {
			t.Fatalf("round %d old JSON model survived", round)
		}
		againJSON, err := mergeContinue(outJSON, true, modelsA, key)
		if err != nil || !bytes.Equal(outJSON, againJSON) {
			t.Fatalf("round %d JSON not idempotent", round)
		}
		modelsAfter := continueTestJSONModels(t, outJSON)
		if len(modelsAfter) != personalCount+len(modelsA) {
			t.Fatalf("round %d JSON model count wrong", round)
		}
		for i, name := range personalNames {
			if modelsAfter[i]["title"] != name {
				t.Fatalf("round %d JSON personal order changed", round)
			}
		}
		modelsB := []string{modelPool[rng.IntN(len(modelPool))]}
		changedJSON, err := mergeContinue(outJSON, true, modelsB, key)
		if err != nil {
			t.Fatalf("round %d JSON change failed: %v", round, err)
		}
		changedAgainJSON, err := mergeContinue(changedJSON, true, modelsB, key)
		if err != nil || !bytes.Equal(changedJSON, changedAgainJSON) {
			t.Fatalf("round %d changed JSON not idempotent", round)
		}
		changedModels := continueTestJSONModels(t, changedJSON)
		if len(changedModels) != personalCount+1 {
			t.Fatalf("round %d changed JSON model count wrong", round)
		}
		for i := range personalModels {
			if changedModels[i]["model"] != personalModels[i] {
				t.Fatalf("round %d changed JSON lost personal entry", round)
			}
		}
		for _, old := range modelsA {
			if old != modelsB[0] && strings.Contains(string(changedJSON), `"model": "`+old+`"`) {
				t.Fatalf("round %d old JSON added model survived", round)
			}
		}
		top := commentPool[rng.IntN(len(commentPool))]
		tail := commentPool[rng.IntN(len(commentPool))]
		originalYAML := []byte(top + "\nname: Config\nversion: 1.0.0\nschema: v1\nmodels:\n" + personalYAML.String() + "  - name: 'Raytone - " + oldModel + "'\n    provider: openai\n    model: '" + oldModel + "'\n    apiBase: '" + continueAPIBase + "'\n    apiKey: old\n" + tail + "\n")
		outYAML, err := mergeContinue(originalYAML, false, modelsA, key)
		if err != nil {
			t.Fatalf("round %d YAML merge failed: %v", round, err)
		}
		if strings.Contains(string(outYAML), oldModel) {
			t.Fatalf("round %d old YAML model survived", round)
		}
		if !strings.Contains(string(outYAML), top+"\n") || !strings.Contains(string(outYAML), tail+"\n") {
			t.Fatalf("round %d YAML comments lost", round)
		}
		if !strings.Contains(string(outYAML), personalYAML.String()) {
			t.Fatalf("round %d YAML personal fields changed", round)
		}
		againYAML, err := mergeContinue(outYAML, false, modelsA, key)
		if err != nil || !bytes.Equal(outYAML, againYAML) {
			t.Fatalf("round %d YAML not idempotent", round)
		}
		yamlModels := continueTestYAMLModels(t, outYAML)
		if len(yamlModels) != personalCount+len(modelsA) {
			t.Fatalf("round %d YAML model count wrong", round)
		}
		changedYAML, err := mergeContinue(outYAML, false, modelsB, key)
		if err != nil {
			t.Fatalf("round %d YAML change failed: %v", round, err)
		}
		changedAgainYAML, err := mergeContinue(changedYAML, false, modelsB, key)
		if err != nil || !bytes.Equal(changedYAML, changedAgainYAML) {
			t.Fatalf("round %d changed YAML not idempotent", round)
		}
		changedYAMLModels := continueTestYAMLModels(t, changedYAML)
		if len(changedYAMLModels) != personalCount+1 {
			t.Fatalf("round %d changed YAML model count wrong", round)
		}
		for i := range personalModels {
			if changedYAMLModels[i]["model"] != personalModels[i] {
				t.Fatalf("round %d changed YAML lost personal entry", round)
			}
		}
		if !strings.Contains(string(changedYAML), top+"\n") || !strings.Contains(string(changedYAML), tail+"\n") || !strings.Contains(string(changedYAML), personalYAML.String()) {
			t.Fatalf("round %d changed YAML damaged comments or personal entries", round)
		}
	}
}

func TestContinueJSONBigNumberProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(77, 78))
	for round := range 30 {
		digits := 22 + rng.IntN(40)
		var number strings.Builder
		number.WriteByte(byte('1' + rng.IntN(9)))
		for range digits - 1 {
			number.WriteByte(byte('0' + rng.IntN(10)))
		}
		raw := number.String()
		original := []byte(`{"keep":` + raw + `,"models":[{"title":"Personal","provider":"openai","model":"p","apiBase":"` + continueAPIBase + `","apiKey":"x","big":` + raw + `}]}`)
		out, err := mergeContinue(original, true, []string{"model-a"}, "key")
		if err != nil {
			t.Fatalf("round %d merge failed: %v", round, err)
		}
		if strings.Count(string(out), raw) != 2 {
			t.Fatalf("round %d big integer not preserved exactly", round)
		}
		var parsed map[string]json.RawMessage
		if err := json.Unmarshal(out, &parsed); err != nil {
			t.Fatalf("round %d output invalid JSON: %v", round, err)
		}
		if string(parsed["keep"]) != raw {
			t.Fatalf("round %d big integer changed", round)
		}
	}
}

func TestContinuePreservesFollowingYAMLFieldsAcrossUpdates(t *testing.T) {
	for _, name := range []string{"-personal", "-1", "-option", "personal"} {
		initial := []byte("models:\n  - name: Raytone - demo\n    provider: openai\n    model: demo\n    apiBase: " + baseURL + "\n    apiKey: old\n" + name + ": keep\n")
		out, err := mergeContinue(initial, false, []string{"new"}, "new-key")
		if err != nil || !strings.Contains(string(out), name+": keep") {
			t.Fatalf("lost personal field %s", name)
		}
	}
}
