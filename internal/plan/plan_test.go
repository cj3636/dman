package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestBuildClassifiesDirectionally(t *testing.T) {
	t.Parallel()
	local, remote := inventories()
	tests := []struct {
		name      string
		direction Direction
		prune     bool
		want      map[string]ActionKind
	}{
		{
			name:      "publish preserves remote-only by default",
			direction: Publish,
			want: map[string]ActionKind{
				"different": Update, "local-only": Create, "remote-only": Preserve, "same": Unchanged,
			},
		},
		{
			name:      "publish prunes remote-only",
			direction: Publish,
			prune:     true,
			want: map[string]ActionKind{
				"different": Update, "local-only": Create, "remote-only": Delete, "same": Unchanged,
			},
		},
		{
			name:      "install preserves local-only by default",
			direction: Install,
			want: map[string]ActionKind{
				"different": Update, "local-only": Preserve, "remote-only": Create, "same": Unchanged,
			},
		},
		{
			name:      "install prunes local-only",
			direction: Install,
			prune:     true,
			want: map[string]ActionKind{
				"different": Update, "local-only": Delete, "remote-only": Create, "same": Unchanged,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Build(tt.direction, tt.prune, local, remote)
			if err != nil {
				t.Fatal(err)
			}
			if err := got.Validate(); err != nil {
				t.Fatalf("built plan did not validate: %v", err)
			}
			if len(got.Actions) != len(tt.want) {
				t.Fatalf("got %d actions, want %d", len(got.Actions), len(tt.want))
			}
			for _, action := range got.Actions {
				if want := tt.want[action.Path]; action.Kind != want {
					t.Errorf("%s = %s, want %s", action.Path, action.Kind, want)
				}
			}
		})
	}
}

func TestBuildTreatsModeOnlyDifferenceAsUnchanged(t *testing.T) {
	t.Parallel()
	local := item("alice", "file", "same content", 0o600)
	remote := item("alice", "file", "same content", 0o644)
	for _, direction := range []Direction{Publish, Install} {
		direction := direction
		t.Run(string(direction), func(t *testing.T) {
			t.Parallel()
			got, err := Build(direction, false, []Item{local}, []Item{remote})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Actions) != 1 || got.Actions[0].Kind != Unchanged {
				t.Fatalf("actions = %+v, want one unchanged action", got.Actions)
			}
			if got.Actions[0].Local.Mode != 0o600 || got.Actions[0].Remote.Mode != 0o644 {
				t.Fatalf("plan discarded observed modes: %+v", got.Actions[0])
			}
		})
	}
}

func TestBuildSupportsEmptyInitialSynchronization(t *testing.T) {
	t.Parallel()
	for _, direction := range []Direction{Publish, Install} {
		direction := direction
		t.Run(string(direction), func(t *testing.T) {
			t.Parallel()
			got, err := Build(direction, false, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got.Actions == nil || len(got.Actions) != 0 {
				t.Fatalf("Actions = %#v, want canonical empty array", got.Actions)
			}
			if err := got.Validate(); err != nil {
				t.Fatalf("empty plan did not validate: %v", err)
			}
			if got.Summary() != (Summary{}) {
				t.Fatalf("Summary() = %+v, want zero summary", got.Summary())
			}
		})
	}
}

func TestBuildIsSortedAndDeterministic(t *testing.T) {
	t.Parallel()
	local := []Item{
		item("z-user", "z", "z", 0o644),
		item("alice", "z", "z", 0o644),
		item("alice", "a", "a", 0o644),
	}
	remote := []Item{item("bob", "m", "m", 0o644)}
	first, err := Build(Publish, false, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(local)
	second, err := Build(Publish, false, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("input order changed ID: %s != %s", first.ID, second.ID)
	}
	want := []string{"alice:a", "alice:z", "bob:m", "z-user:z"}
	for i, action := range first.Actions {
		if got := action.User + ":" + action.Path; got != want[i] {
			t.Errorf("action %d = %s, want %s", i, got, want[i])
		}
	}
}

func TestPlanIDIncludesDirectionPruneActionsAndMode(t *testing.T) {
	t.Parallel()
	local := []Item{item("alice", "file", "content", 0o644)}
	remote := []Item{item("alice", "remote", "remote", 0o644)}
	base, err := Build(Publish, false, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	variants := []Plan{}
	for _, spec := range []struct {
		direction Direction
		prune     bool
		local     []Item
	}{
		{Install, false, local},
		{Publish, true, local},
		{Publish, false, []Item{item("alice", "file", "changed", 0o644)}},
		{Publish, false, []Item{item("alice", "file", "content", 0o755)}},
	} {
		got, err := Build(spec.direction, spec.prune, spec.local, remote)
		if err != nil {
			t.Fatal(err)
		}
		variants = append(variants, got)
	}
	for _, variant := range variants {
		if variant.ID == base.ID {
			t.Errorf("materially different plan retained ID %s", base.ID)
		}
	}
}

func TestValidateRejectsMalformedOrTamperedPlans(t *testing.T) {
	t.Parallel()
	base, err := Build(Publish, false,
		[]Item{item("alice", "a", "a", 0o644), item("alice", "b", "b", 0o644)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]func(Plan) Plan{
		"version":   func(p Plan) Plan { p.Version++; return p },
		"direction": func(p Plan) Plan { p.Direction = "sideways"; return p },
		"id":        func(p Plan) Plan { p.ID = strings.Repeat("0", 64); return p },
		"uppercase id": func(p Plan) Plan {
			p.ID = strings.ToUpper(p.ID)
			return p
		},
		"unsorted": func(p Plan) Plan {
			p.Actions[0], p.Actions[1] = p.Actions[1], p.Actions[0]
			return p
		},
		"duplicate": func(p Plan) Plan {
			p.Actions[1].Path = p.Actions[0].Path
			return p
		},
		"case collision": func(p Plan) Plan {
			p.Actions[1].Path = strings.ToUpper(p.Actions[0].Path)
			return p
		},
		"bad path": func(p Plan) Plan { p.Actions[0].Path = "../a"; return p },
		"bad user": func(p Plan) Plan { p.Actions[0].User = "../alice"; return p },
		"bad state": func(p Plan) Plan {
			p.Actions[0].Local.Size = -1
			return p
		},
		"misclassified": func(p Plan) Plan { p.Actions[0].Kind = Delete; return p },
		"both states absent": func(p Plan) Plan {
			p.Actions[0].Local = nil
			p.Actions[0].Remote = nil
			return p
		},
		"null actions": func(p Plan) Plan { p.Actions = nil; return p },
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			candidate := clonePlan(base)
			candidate = mutate(candidate)
			if err := candidate.Validate(); err == nil {
				t.Fatal("Validate succeeded")
			}
		})
	}
}

func TestBuildRejectsInvalidAndDuplicateInventory(t *testing.T) {
	t.Parallel()
	valid := item("alice", "file", "data", 0o644)
	tests := []struct {
		name  string
		items []Item
	}{
		{"duplicate", []Item{valid, valid}},
		{"case collision", []Item{valid, item("alice", "FILE", "other", 0o644)}},
		{"invalid user", []Item{{User: "..", Path: valid.Path, State: valid.State}}},
		{"invalid path", []Item{{User: valid.User, Path: "../file", State: valid.State}}},
		{"invalid size", []Item{{User: valid.User, Path: valid.Path, State: FileState{Size: -1, SHA256: valid.State.SHA256, Mode: 0o644}}}},
		{"invalid hash", []Item{{User: valid.User, Path: valid.Path, State: FileState{SHA256: "nope", Mode: 0o644}}}},
		{"invalid mode", []Item{{User: valid.User, Path: valid.Path, State: FileState{SHA256: valid.State.SHA256, Mode: 0o1000}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := Build(Publish, false, tt.items, nil); err == nil {
				t.Fatal("Build succeeded")
			}
		})
	}
	if _, err := Build("sideways", false, nil, nil); err == nil {
		t.Fatal("Build accepted invalid direction")
	}
}

func TestBuildRejectsFileDirectoryTopologyTransition(t *testing.T) {
	t.Parallel()
	local := []Item{item("alice", "foo/bar", "child", 0o644)}
	remote := []Item{item("alice", "foo", "file", 0o644)}
	for _, prune := range []bool{false, true} {
		if _, err := Build(Publish, prune, local, remote); err == nil || !strings.Contains(err.Error(), "topology transition") {
			t.Fatalf("Build(prune=%v) error = %v", prune, err)
		}
	}
}

func TestBuildRejectsTransferByteOverflow(t *testing.T) {
	t.Parallel()
	first := item("alice", "a", "a", 0o644)
	first.State.Size = math.MaxInt64
	second := item("alice", "b", "b", 0o644)
	second.State.Size = 1
	if _, err := Build(Publish, false, []Item{first, second}, nil); err == nil || !strings.Contains(err.Error(), "overflows") {
		t.Fatalf("Build() error = %v, want transfer size overflow", err)
	}
}

func TestSummaryAndActionHelpers(t *testing.T) {
	t.Parallel()
	local, remote := inventories()
	p, err := Build(Publish, true, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	summary := p.Summary()
	if summary.Creates != 1 || summary.Updates != 1 || summary.Deletes != 1 || summary.Unchanged != 1 || summary.Preserved != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	wantBytes := stateFor("local-only", 0o644).Size + stateFor("local-new", 0o755).Size
	if summary.Mutations != 3 || summary.TransferFiles != 2 || summary.TransferBytes != wantBytes {
		t.Fatalf("unexpected transfer summary: %+v", summary)
	}
	if len(p.TransferActions()) != 2 || len(p.MutationActions()) != 3 {
		t.Fatalf("unexpected helper counts: transfer=%d mutations=%d", len(p.TransferActions()), len(p.MutationActions()))
	}

	create := actionByPath(t, p, "local-only")
	source, ok := p.SourceState(create)
	if !ok || *source != stateFor("local-only", 0o644) {
		t.Fatalf("unexpected source: %+v, %v", source, ok)
	}
	if _, ok := p.TargetState(create); ok {
		t.Fatal("create unexpectedly had target state")
	}
	source.Size = 999
	if p.Actions[1].Local != nil && p.Actions[1].Local.Size == 999 {
		t.Fatal("SourceState returned mutable plan storage")
	}

	transfers := p.TransferActions()
	transfers[0].Local.Size = 888
	if actionByPath(t, p, transfers[0].Path).Local.Size == 888 {
		t.Fatal("TransferActions returned mutable plan storage")
	}
}

func TestInstallSourceIsRemote(t *testing.T) {
	t.Parallel()
	local, remote := inventories()
	p, err := Build(Install, true, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	update := actionByPath(t, p, "different")
	source, ok := p.SourceState(update)
	if !ok || *source != stateFor("remote-new", 0o644) {
		t.Fatalf("unexpected install source: %+v", source)
	}
	target, ok := p.TargetState(update)
	if !ok || *target != stateFor("local-new", 0o755) {
		t.Fatalf("unexpected install target: %+v", target)
	}
	item, ok := p.SourceItem(update)
	if !ok || item.User != update.User || item.Path != update.Path || item.State != *source {
		t.Fatalf("unexpected source item: %+v, %v", item, ok)
	}
	deleted := actionByPath(t, p, "local-only")
	if _, ok := p.SourceState(deleted); ok {
		t.Fatal("delete unexpectedly has a source state")
	}
}

func inventories() ([]Item, []Item) {
	return []Item{
			item("alice", "same", "same", 0o644),
			item("alice", "local-only", "local-only", 0o644),
			item("alice", "different", "local-new", 0o755),
		}, []Item{
			item("alice", "remote-only", "remote-only", 0o600),
			item("alice", "different", "remote-new", 0o644),
			item("alice", "same", "same", 0o644),
		}
}

func item(user, path, contents string, mode uint32) Item {
	return Item{User: user, Path: path, State: stateFor(contents, mode)}
}

func stateFor(contents string, mode uint32) FileState {
	digest := sha256.Sum256([]byte(contents))
	return FileState{Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:]), Mode: mode}
}

func actionByPath(t *testing.T, p Plan, path string) Action {
	t.Helper()
	for _, action := range p.Actions {
		if action.Path == path {
			return action
		}
	}
	t.Fatalf("no action for %q", path)
	return Action{}
}

func clonePlan(p Plan) Plan {
	p.Actions = slices.Clone(p.Actions)
	for i := range p.Actions {
		p.Actions[i] = cloneAction(p.Actions[i])
	}
	return p
}
