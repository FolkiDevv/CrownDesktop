package telemetry

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v2"
)

// The envelope and the header against the contract: testdata/contract is a copy of crown-telemetry's openapi.yaml 1.4.0
// and fixtures (testdata/contract/README.md); testdata/batch.desktop.json is the batch this package builds.

const contractDir = "testdata/contract"

// loadSchemas is components.schemas of the copied openapi.yaml.
func loadSchemas(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(contractDir, "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var root yamlNode
	if err := yaml.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	if raw, err = json.Marshal(root.json()); err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Info       struct{ Version string }
		Components struct{ Schemas map[string]any }
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Info.Version != "1.4.0" {
		t.Fatalf("the copy is contract %s; check the tests below against the new copy", spec.Info.Version)
	}
	return spec.Components.Schemas
}

// validate checks value against the JSON Schema subset the contract uses and returns what fails. A keyword it does not
// know fails too, so a new keyword in the contract cannot pass unchecked.
func validate(schemas map[string]any, schema any, value any, path string) []string {
	s, ok := schema.(map[string]any)
	if !ok {
		return []string{path + ": the schema is not an object"}
	}
	var errs []string
	fail := func(format string, args ...any) { errs = append(errs, path+": "+fmt.Sprintf(format, args...)) }
	keys := make([]string, 0, len(s))
	for key := range s {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		rule := s[key]
		switch key {
		case "description", "format", "examples", "example", "title", "default", "deprecated", "contentEncoding",
			"contentMediaType", "$comment", "readOnly", "writeOnly":
		case "$ref":
			name := strings.TrimPrefix(rule.(string), "#/components/schemas/")
			target, ok := schemas[name]
			if !ok {
				fail("no schema %s", rule)
				continue
			}
			errs = append(errs, validate(schemas, target, value, path)...)
		case "allOf":
			for _, sub := range rule.([]any) {
				errs = append(errs, validate(schemas, sub, value, path)...)
			}
		case "anyOf", "oneOf":
			matched := 0
			var reasons []string
			for _, sub := range rule.([]any) {
				subErrs := validate(schemas, sub, value, path)
				if len(subErrs) == 0 {
					matched++
				} else {
					reasons = append(reasons, strings.Join(subErrs, "; "))
				}
			}
			if matched == 0 || (key == "oneOf" && matched > 1) {
				fail("%s matched %d: %s", key, matched, strings.Join(reasons, " | "))
			}
		case "not":
			if len(validate(schemas, rule, value, path)) == 0 {
				fail("matches not")
			}
		case "if":
			branch := "else"
			if len(validate(schemas, rule, value, path)) == 0 {
				branch = "then"
			}
			if sub, ok := s[branch]; ok {
				for _, err := range validate(schemas, sub, value, path) {
					errs = append(errs, err+" (if → "+branch+")")
				}
			}
		case "then", "else":
			if _, ok := s["if"]; !ok {
				fail("%s without if", key)
			}
		case "type":
			types, ok := rule.([]any)
			if !ok {
				types = []any{rule}
			}
			if !slices.ContainsFunc(types, func(want any) bool { return hasType(value, want.(string)) }) {
				fail("%v is not %v", value, rule)
			}
		case "enum":
			if !slices.ContainsFunc(rule.([]any), func(v any) bool { return reflect.DeepEqual(v, value) }) {
				fail("%v is not in %v", value, rule)
			}
		case "const":
			if !reflect.DeepEqual(rule, value) {
				fail("%v is not %v", value, rule)
			}
		case "pattern":
			if text, ok := value.(string); ok && !regexp.MustCompile(rule.(string)).MatchString(text) {
				fail("%q does not match %s", text, rule)
			}
		case "minLength", "maxLength":
			if text, ok := value.(string); ok && !within(key, float64(utf8.RuneCountInString(text)), rule) {
				fail("length %d, %s %v", utf8.RuneCountInString(text), key, rule)
			}
		case "minimum", "maximum":
			if number, ok := value.(float64); ok && !within(key, number, rule) {
				fail("%v, %s %v", number, key, rule)
			}
		case "minItems", "maxItems":
			if items, ok := value.([]any); ok && !within(key, float64(len(items)), rule) {
				fail("%d items, %s %v", len(items), key, rule)
			}
		case "items":
			if items, ok := value.([]any); ok {
				for i, item := range items {
					errs = append(errs, validate(schemas, rule, item, fmt.Sprintf("%s[%d]", path, i))...)
				}
			}
		case "required":
			if object, ok := value.(map[string]any); ok {
				for _, name := range rule.([]any) {
					if _, ok := object[name.(string)]; !ok {
						fail("no %s", name)
					}
				}
			}
		case "properties":
			if object, ok := value.(map[string]any); ok {
				for name, sub := range rule.(map[string]any) {
					if v, ok := object[name]; ok {
						errs = append(errs, validate(schemas, sub, v, path+"."+name)...)
					}
				}
			}
		case "propertyNames":
			if object, ok := value.(map[string]any); ok {
				for name := range object {
					errs = append(errs, validate(schemas, rule, name, path+" key "+name)...)
				}
			}
		case "additionalProperties":
			object, ok := value.(map[string]any)
			if !ok {
				continue
			}
			known, _ := s["properties"].(map[string]any)
			for name, v := range object {
				if _, ok := known[name]; ok {
					continue
				}
				if rule == false {
					fail("unknown %s", name)
				} else if sub, ok := rule.(map[string]any); ok {
					errs = append(errs, validate(schemas, sub, v, path+"."+name)...)
				}
			}
		default:
			fail("the validator does not know the keyword %s", key)
		}
	}
	return errs
}

func hasType(value any, want string) bool {
	switch v := value.(type) {
	case nil:
		return want == "null"
	case bool:
		return want == "boolean"
	case string:
		return want == "string"
	case float64:
		return want == "number" || want == "integer" && v == math.Trunc(v)
	case []any:
		return want == "array"
	case map[string]any:
		return want == "object"
	}
	return false
}

func within(key string, have float64, limit any) bool {
	if strings.HasPrefix(key, "min") {
		return have >= limit.(float64)
	}
	return have <= limit.(float64)
}

func readJSON(t *testing.T, name string) any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(contractDir, "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(name, err)
	}
	return value
}

func check(schemas map[string]any, schema string, value any) []string {
	return validate(schemas, map[string]any{"$ref": "#/components/schemas/" + schema}, value, schema)
}

// The validator passes every fixture of the contract.
func TestTheContractFixturesPass(t *testing.T) {
	var index struct {
		Fixtures []struct{ File, Schema string }
	}
	raw, _ := json.Marshal(readJSON(t, "index.json"))
	if err := json.Unmarshal(raw, &index); err != nil || len(index.Fixtures) < 40 {
		t.Fatal(err, len(index.Fixtures))
	}
	schemas := loadSchemas(t)
	for _, fixture := range index.Fixtures {
		if errs := check(schemas, fixture.Schema, readJSON(t, fixture.File)); len(errs) > 0 {
			t.Errorf("%s: %v", fixture.File, errs)
		}
	}
}

// The validator sees the platform rule of 1.3.0: a desktop batch goes without the android fields, an android one (no
// platform, or platform android) needs them, an unknown platform is an error, and process core is known.
func TestThePlatformRule(t *testing.T) {
	schemas := loadSchemas(t)
	desktop := readDesktopBatch(t)
	if errs := check(schemas, "EventBatch", desktop); len(errs) > 0 {
		t.Fatal(errs)
	}
	android := readJSON(t, "http/events.request.json").(map[string]any)
	delete(android, "sdk")
	if errs := strings.Join(check(schemas, "EventBatch", android), "\n"); !strings.Contains(errs, "no sdk") {
		t.Errorf("an android batch without sdk: %s", errs)
	}
	android["platform"] = "android"
	if errs := strings.Join(check(schemas, "EventBatch", android), "\n"); !strings.Contains(errs, "no sdk") {
		t.Errorf("platform android without sdk: %s", errs)
	}
	without := readDesktopBatch(t)
	delete(without, "platform")
	errs := strings.Join(check(schemas, "EventBatch", without), "\n")
	for _, want := range []string{"no sdk", "no manufacturer", "no boot"} {
		if !strings.Contains(errs, want) {
			t.Errorf("a batch without platform passed without %q:\n%s", want, errs)
		}
	}
	desktop["platform"] = "ios"
	if errs := check(schemas, "EventBatch", desktop); len(errs) == 0 {
		t.Error("an unknown platform passed")
	}
	process := readDesktopBatch(t)
	process["events"].([]any)[0].(map[string]any)["process"] = "service"
	if errs := check(schemas, "EventBatch", process); len(errs) == 0 {
		t.Error("an unknown process passed")
	}
}

// The runner shapes of 1.4.0 (#240): a read is the envelope alone, a score of 0 or a nickname outside the rule never
// goes (the sender leaves them out or refuses them), and a board holds at most ten scores.
func TestTheRunnerSchemas(t *testing.T) {
	schemas := loadSchemas(t)
	request := func(fields map[string]any) map[string]any {
		r := readJSON(t, "http/runner.request.json").(map[string]any)
		delete(r, "score")
		delete(r, "nickname")
		for k, v := range fields {
			r[k] = v
		}
		return r
	}
	for _, fields := range []map[string]any{{}, {"score": 1.0}, {"score": 1e6}, {"nickname": "Ёжик_77"}, {"score": 5.0, "nickname": "Nova"}} {
		if errs := check(schemas, "RunnerRequest", request(fields)); len(errs) > 0 {
			t.Errorf("%v: %v", fields, errs)
		}
	}
	for _, fields := range []map[string]any{{"score": 0.0}, {"score": 1e6 + 1}, {"nickname": "a"}, {"nickname": "Nova Star"}, {"nickname": ""}} {
		if errs := check(schemas, "RunnerRequest", request(fields)); len(errs) == 0 {
			t.Errorf("%v passed", fields)
		}
	}
	board := readJSON(t, "http/runner.200.json").(map[string]any)
	board["top"] = append(board["top"].([]any), 100.0)
	board["nicknames"] = append(board["nicknames"].([]any), "Extra")
	if errs := check(schemas, "RunnerBoard", board); len(errs) == 0 {
		t.Error("a board of eleven passed")
	}
}

func readDesktopBatch(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/batch.desktop.json")
	if err != nil {
		t.Fatal(err)
	}
	var batch map[string]any
	if err := json.Unmarshal(raw, &batch); err != nil {
		t.Fatal(err)
	}
	return batch
}

// What this package builds, a header from Header and events from Emit (the core) and Record (the client), is the
// desktop fixture: the same keys and values but the random ids and this machine's platform and abi.
func TestTheBatchMatchesTheDesktopFixture(t *testing.T) {
	c := &clock{now: t0}
	network := NetEthernet
	values, err := ParseBuildValues("https://t.example.org", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	tm := newTelemetry(ParseConfig(values.URL, values.Domains, values.Keys), c.Now,
		func() int64 { return 90_000_000 + c.now.Sub(t0).Milliseconds() },
		func() NetContext { return NetContext{Type: network} })
	tm.SetDevice(subs(own1, foreign), Device{AppVersion: "1.0.0-pre.3", OSVersion: "10.0.26200", Model: "Example Laptop 1"})

	tm.Emit("connect_attempt", map[string]any{
		"outcome": "connected", "connect_ms": 840, "first_ok_ms": 1200, "mode": "auto",
		"server": map[string]any{"name": "Test Server A"},
	})
	c.now, network = t0.Add(30*time.Second), NetWifi
	sub := SubHash("AAAA1111")
	if _, err := tm.Record("subscription_update", []byte(`{"sub":"`+sub+`","trigger":"auto","outcome":"ok",`+
		`"duration_ms":1300,"received":12,"admitted":10}`)); err != nil {
		t.Fatal(err)
	}
	c.now = t0.Add(time.Minute)

	queued := tm.Pending(MaxEvents, MaxBytes)
	if len(queued) != 2 {
		t.Fatal(queued)
	}
	raw, _ := json.Marshal(tm.Header(queued[0].VC))
	var batch map[string]any
	json.Unmarshal(raw, &batch)
	var events []any
	for _, e := range queued {
		var event any
		json.Unmarshal(e.Body, &event)
		events = append(events, event)
	}
	batch["events"] = events
	if errs := check(loadSchemas(t), "EventBatch", batch); len(errs) > 0 {
		t.Fatal(errs)
	}

	want := readDesktopBatch(t)
	if batch["abi"] != runtime.GOARCH || batch["platform"] != Platform() {
		t.Fatal(batch["abi"], batch["platform"])
	}
	batch["abi"], batch["platform"] = want["abi"], want["platform"]
	for i, event := range events {
		event := event.(map[string]any)
		if event["id"] != queued[i].ID || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(queued[i].ID) {
			t.Fatal(event["id"])
		}
		event["id"] = want["events"].([]any)[i].(map[string]any)["id"]
	}
	if !reflect.DeepEqual(batch, want) {
		got, _ := json.MarshalIndent(batch, "", "  ")
		t.Fatalf("the batch differs from the fixture:\n%s", got)
	}
}

// yamlNode decodes YAML as YAML 1.2 reads it, the version of OpenAPI 3.1: yaml.v2 (YAML 1.1) would turn the field n
// of the contract into false. yaml.v2 cannot hand the string 'null' to a decoder of its own, so a mapping or a list that
// holds one is taken as yaml.v2 reads it: in this contract those are lists of type names and enum values.
type yamlNode struct{ value any }

func (n *yamlNode) UnmarshalYAML(unmarshal func(any) error) error {
	var raw any
	if err := unmarshal(&raw); err != nil {
		return err
	}
	switch v := raw.(type) {
	case map[any]any:
		var m map[string]*yamlNode
		if err := unmarshal(&m); err != nil {
			n.value = plainYAML(v)
			return nil
		}
		object := map[string]any{}
		for key, value := range m {
			object[key] = value.json()
		}
		n.value = object
	case []any:
		var s []*yamlNode
		if err := unmarshal(&s); err != nil {
			n.value = plainYAML(v)
			return nil
		}
		array := []any{}
		for _, value := range s {
			array = append(array, value.json())
		}
		n.value = array
	case bool:
		var text string
		if err := unmarshal(&text); err != nil {
			return err
		}
		n.value = v
		if text != "true" && text != "false" {
			n.value = text
		}
	case int:
		n.value = float64(v)
	default:
		n.value = v
	}
	return nil
}

func (n *yamlNode) json() any {
	if n == nil {
		return nil
	}
	return n.value
}

// plainYAML is a value as yaml.v2 decoded it, in the types of encoding/json.
func plainYAML(value any) any {
	switch v := value.(type) {
	case map[any]any:
		object := map[string]any{}
		for key, item := range v {
			object[fmt.Sprint(key)] = plainYAML(item)
		}
		return object
	case []any:
		array := []any{}
		for _, item := range v {
			array = append(array, plainYAML(item))
		}
		return array
	case int:
		return float64(v)
	}
	return value
}
