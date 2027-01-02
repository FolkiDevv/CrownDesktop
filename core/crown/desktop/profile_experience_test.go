package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/selector/crownauto"
	"ThroneCore/crown/selector/experience"
	"github.com/sagernet/sing-box/option"
	"google.golang.org/protobuf/proto"
)

type experienceRPC struct {
	trafficRecorder
	data     []byte
	revision int64
	asked    []int64
}

func (r *experienceRPC) request(name string, in, out proto.Message) error {
	if name != "CrownQueryAutoMemory" {
		return r.trafficRecorder.request(name, in, out)
	}
	r.asked = append(r.asked, in.(*api.QueryAutoMemoryRequest).KnownRevision)
	if name == r.fail {
		return ErrProfilePath
	}
	reply := out.(*api.AutoMemory)
	reply.Revision, reply.Memory = r.revision, r.data
	return nil
}

func experienceAuto(t *testing.T, vm bool) *profileWindow {
	t.Helper()
	w := routeFixture(t, vm)
	if sessionExperience(w.experienceSession(t.Context())) != nil {
		t.Fatal("fixed server learned")
	}
	for id, c := range w.list.choices {
		if c == routing.AutoChoice() {
			selectAndWait(w, t.Context(), command{Action: "select", Server: id})
			break
		}
	}
	if w.list.view.Selection.Effective != routing.AutoChoice() {
		t.Fatal("missing Auto")
	}
	return w
}

func experiencePlan(t *testing.T, w *profileWindow) (context.Context, []byte) {
	t.Helper()
	ctx := w.experienceSession(w.trafficSession(t.Context()))
	tx, err := w.source.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var rev int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs) != nil || rev != w.list.generation {
		t.Fatal("stale")
	}
	c := &ProfileConnector{selectorURL: profileCheckURL, routes: w.list.routes, protection: w.list.protection}
	req, err := c.verifiedRequest(ctx, tx, w.list.view, prefs)
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = c.trafficContext(ctx, w.list.view, req)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, req.Config
}

func experienceEdit(t *testing.T, w *profileWindow, action string) {
	t.Helper()
	wire := fmt.Sprintf(`{"id":2,"action":"pages","value":{"experience":{"action":%q,"revision":%q}}}`, action, w.experienceView().Revision)
	cmd, err := profileCommand(wire, 1, profileProtocol, true)
	if err != nil {
		t.Fatal(err)
	}
	w.experienceCommand(t.Context(), cmd.page.experience)
	if w.choiceDone == nil {
		t.Fatal("edit refused", action)
	}
	result := <-w.choiceDone
	w.finishChoice(result)
	if result.err != nil {
		t.Fatal(result.err)
	}
}

func TestProfileExperienceLifecycle(t *testing.T) {
	w := experienceAuto(t, false)
	if v := w.experienceView(); !v.Available || !v.Enabled || !v.Editable || v.Saved {
		t.Fatal("wrong defaults")
	}
	ctx, config := experiencePlan(t, w)
	rpc := &experienceRPC{}
	if err := startExperience(ctx, rpc, config); err != nil || !rpc.prepare.AutoLearning || rpc.prepare.AutoSelectorTag != "proxy" || !slices.Equal(rpc.prepare.ManagedSelectorTags, []string{"proxy"}) || len(rpc.prepare.AutoMemory) > 0 ||
		!slices.Equal(rpc.methods, []string{"CheckConfig", "CrownPrepareStart", "Start"}) {
		t.Fatal("bad prepare", err)
	}
	if loadExperience(ctx, nil, []byte("{}")) == nil {
		t.Fatal("replacement config accepted")
	}
	// Use real core experience with two synthetic physical network names.
	now := time.Now()
	names := map[string]string{"a": "synthetic-private-a", "b": "synthetic-private-b"}
	policies := map[string]string{"proxy": "auto"}
	memory := experience.New()
	view := memory.View(names, policies)
	view.Enter("network-west")
	view.Picked("proxy", "a", now)
	view.Enter("network-east")
	view.Picked("proxy", "b", now)
	rpc.data, rpc.revision = memory.Export(now)
	rev := rpc.revision
	s := sessionExperience(ctx)
	if err := pollExperience(ctx, rpc, s.next.Add(-time.Millisecond)); err != nil || len(rpc.asked) != 0 {
		t.Fatal("too soon")
	}
	if err := pollExperience(ctx, rpc, s.next); err != nil || !w.experienceView().Saved {
		t.Fatal("not saved", err)
	}
	path := filepath.Join(w.source.systemDir, routing.MemoryPath)
	disk, err := os.ReadFile(path)
	if err != nil || len(disk) == 0 || bytes.Contains(disk, []byte("network-")) || bytes.Contains(disk, []byte("synthetic-")) {
		t.Fatal("private memory", err)
	}
	wire, _ := json.Marshal(w.experienceView())
	if bytes.Contains(wire, []byte("places")) || bytes.Contains(wire, []byte("network-")) {
		t.Fatal("memory crossed UI boundary")
	}
	rpc.data, rpc.revision = nil, rev+1
	if err := pollExperience(ctx, rpc, s.next); err != nil {
		t.Fatal(err)
	}
	rpc.data = []byte("invalid")
	if err := pollExperience(ctx, rpc, s.next); err != nil {
		t.Fatal(err)
	}
	finishExperience(ctx, rpc)
	if !slices.Equal(rpc.asked, []int64{0, rev, rev, rev}) || s.keeper != nil {
		t.Fatal("revision or final query", rpc.asked)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, disk) {
		t.Fatal("empty or invalid reply overwrote memory")
	}

	before := w.list.view.Selection
	experienceEdit(t, w, "off")
	reloaded, err := w.source.load(t.Context(), nil)
	if err != nil || reloaded.learning || reloaded.view.Selection != before {
		t.Fatal("opt out changed choice", err)
	}
	w.list = reloaded
	off, original := experiencePlan(t, w)
	if sessionExperience(off) != nil || !bytes.Contains(original, []byte("crown-auto-selector")) || !w.experienceView().Saved {
		t.Fatal("opt-out failed")
	}
	experienceEdit(t, w, "on")
	restart, config := experiencePlan(t, w)
	rpc.fail = "Start"
	if err := startExperience(restart, rpc, config); !errors.Is(err, ErrProfileStart) {
		t.Fatal("failed child accepted")
	}
	rpc.fail = ""
	if err := startExperience(restart, rpc, config); err != nil || sessionExperience(restart).keeper.Revision() != 0 {
		t.Fatal("failed restart", err)
	}
	recovered := experience.New()
	if err := recovered.Import(rpc.prepare.AutoMemory, now); err != nil {
		t.Fatal(err)
	}
	learned := recovered.View(names, policies)
	for network, server := range map[string]string{"network-west": "a", "network-east": "b"} {
		learned.Enter(network)
		if !slices.Equal(learned.Pick("proxy", now), []string{server}) {
			t.Fatal("lost network isolation")
		}
	}
	learned.Enter("unknown")
	if learned.Known() {
		t.Fatal("unknown network acquired another network's picks")
	}
	finishExperience(restart, rpc)
	experienceEdit(t, w, "reset")
	if _, err := os.Stat(path); !os.IsNotExist(err) || w.experienceView().Saved || !w.list.learning || w.list.view.Selection != before {
		t.Fatal("reset failed")
	}
}

func TestProfileExperienceOverlayAndConversion(t *testing.T) {
	w := experienceAuto(t, false)
	routeWrite(t, w, `"mode":"smart"`)
	ctx, config := experiencePlan(t, w)
	rpc := &experienceRPC{}
	if err := w.traffic.start(ctx, rpc, config); err != nil || !rpc.prepare.AutoLearning || !rpc.prepare.Overlay || rpc.prepare.AutoSelectorTag != "proxy" {
		t.Fatal("overlay lost", err)
	}
	var plan struct {
		Outbounds []json.RawMessage `json:"outbounds"`
	}
	if json.Unmarshal(config, &plan) != nil || len(plan.Outbounds) < 3 {
		t.Fatal("missing members")
	}
	var selector option.AutoSelectorOutboundOptions
	var tag struct{ Type, Tag string }
	if json.Unmarshal(plan.Outbounds[0], &selector) != nil || json.Unmarshal(plan.Outbounds[0], &tag) != nil {
		t.Fatal("invalid selector")
	}
	opts := option.Options{Outbounds: []option.Outbound{{Type: tag.Type, Tag: tag.Tag, Options: &selector}}}
	if !slices.Equal(crownauto.Convert(&opts, rpc.prepare.ManagedSelectorTags), []string{"proxy"}) {
		t.Fatal("core cannot apply learning")
	}
	converted := opts.Outbounds[0].Options.(*crownauto.Options)
	if !slices.Equal(converted.Outbounds, selector.Outbounds) || len(converted.Outbounds) != 2 || converted.URL != profileCheckURL || !slices.EqualFunc(converted.Tiers, selector.Tiers, slices.Equal[[]string]) {
		t.Fatal("conversion changed topology")
	}
	rpc.fail = "CrownQueryAutoMemory"
	if !errors.Is(pollExperience(ctx, rpc, sessionExperience(ctx).next), ErrProfilePath) {
		t.Fatal("broken pipe reused")
	}
}

func TestProfileExperienceBoundaries(t *testing.T) {
	vm := experienceAuto(t, true)
	if v := vm.experienceView(); v.Available || v.Editable || v.Enabled || sessionExperience(vm.experienceSession(t.Context())) != nil {
		t.Fatal("stand learned")
	}
	vm.experienceCommand(t.Context(), experienceChange{"on", vm.list.generation})
	if vm.choiceDone != nil {
		t.Fatal("stand edits allowed")
	}
	for _, raw := range []string{`{"action":"reset","revision":"-1"}`, `{"action":"on","revision":"01"}`, `{"action":"off","revision":1}`, `{"action":"reset","revision":"1","name":"x"}`, `{"action":"off","revision":"1","revision":"2"}`, `{"action":"query","revision":"1"}`} {
		var c experienceChange
		if c.decode([]byte(raw)) {
			t.Fatal("invalid experience command")
		}
	}
	for _, raw := range []string{`{"auto_learning":"true"}`, `{"auto_learning":null}`, `{"auto_learning":true,"auto_learning":false}`} {
		if _, err := learningEnabled([]byte(raw)); err == nil {
			t.Fatal("malformed opt-in accepted")
		}
	}
	w := experienceAuto(t, false)
	change := experienceChange{"off", w.list.generation}
	stale := w.list
	stale.settings[0] ^= 1
	if _, err := w.source.saveExperience(t.Context(), stale, change); !errors.Is(err, catalog.ErrChanged) {
		t.Fatal("stale snapshot")
	}
	if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=revision+1"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.source.saveExperience(t.Context(), w.list, change); !errors.Is(err, catalog.ErrChanged) {
		t.Fatal("stale generation")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(w.source.systemDir, "crown")); err == nil {
		if _, _, safe := experiencePath(w.source.systemDir); safe {
			t.Fatal("linked directory accepted")
		}
	}
}
