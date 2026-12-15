// Copyright (C) 2026 Kumo inc. and its affiliates. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package module

import (
	"sync"
	"testing"

	"github.com/beego/beego/v2/server/web"
	"github.com/spf13/viper"
)

// testModule is a minimal Module implementation for registry tests.
type testModule struct {
	name string
	deps []string
}

func (m *testModule) Name() string                      { return m.name }
func (m *testModule) Init() error                       { return nil }
func (m *testModule) OnConfigLoaded(*viper.Viper) error { return nil }
func (m *testModule) OnConfigChanged(*viper.Viper) error {
	return nil
}
func (m *testModule) ConfigPrefix() string            { return "" }
func (m *testModule) IsPublic() bool                  { return true }
func (m *testModule) Router() web.ControllerInterface { return nil }
func (m *testModule) Methods() []ModuleMethod         { return nil }
func (m *testModule) Dependencies() []string          { return m.deps }

func newTestModule(name string, deps ...string) *testModule {
	return &testModule{name: name, deps: deps}
}

func namesOf(mods []Module) []string {
	names := make([]string, len(mods))
	for i, m := range mods {
		names[i] = m.Name()
	}
	return names
}

func assertNames(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("names[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func positionMap(names []string) map[string]int {
	m := make(map[string]int, len(names))
	for i, n := range names {
		m[n] = i
	}
	return m
}

func TestRegistryAddAndGet(t *testing.T) {
	r := NewRegistry()
	a := newTestModule("a")
	if err := r.Add(a); err != nil {
		t.Fatalf("Add(a): %v", err)
	}
	if got := r.Get("a"); got != a {
		t.Errorf("Get(a) = %v, want %v", got, a)
	}
	if !r.Has("a") {
		t.Error("Has(a) = false, want true")
	}
	if r.Has("missing") {
		t.Error("Has(missing) = true, want false")
	}
	if r.Len() != 1 {
		t.Errorf("Len() = %d, want 1", r.Len())
	}
}

func TestRegistryAddRejectsInvalid(t *testing.T) {
	r := NewRegistry()

	if err := r.Add(nil); err == nil {
		t.Error("Add(nil) = nil, want error")
	}
	if err := r.Add(newTestModule("")); err == nil {
		t.Error("Add(empty name) = nil, want error")
	}

	if err := r.Add(newTestModule("a")); err != nil {
		t.Fatalf("Add(a): %v", err)
	}
	if err := r.Add(newTestModule("a")); err == nil {
		t.Error("Add(duplicate a) = nil, want error")
	}

	if err := r.Add(newTestModule("b", "missing")); err == nil {
		t.Error("Add(b depending on unregistered module) = nil, want error")
	}
	if err := r.Add(newTestModule("c", "c")); err == nil {
		t.Error("Add(c depending on itself) = nil, want error")
	}
	if err := r.Add(newTestModule("d", "")); err == nil {
		t.Error("Add(d with empty dependency name) = nil, want error")
	}
}

func TestRegistryModulesTopologicalOrder(t *testing.T) {
	r := NewRegistry()
	// Chain: a <- b <- c (b depends on a, c depends on b).
	r.MustAdd(newTestModule("a"))
	r.MustAdd(newTestModule("b", "a"))
	r.MustAdd(newTestModule("c", "b"))

	mods, err := r.Modules()
	if err != nil {
		t.Fatalf("Modules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b", "c"})
}

func TestRegistryDiamondDependency(t *testing.T) {
	r := NewRegistry()
	// Diamond: b and c depend on a; d depends on b and c.
	r.MustAdd(newTestModule("a"))
	r.MustAdd(newTestModule("b", "a"))
	r.MustAdd(newTestModule("c", "a"))
	r.MustAdd(newTestModule("d", "b", "c"))

	mods, err := r.Modules()
	if err != nil {
		t.Fatalf("Modules(): %v", err)
	}
	names := namesOf(mods)
	if len(names) != 4 {
		t.Fatalf("got %d modules, want 4: %v", len(names), names)
	}
	if names[0] != "a" {
		t.Errorf("first module = %q, want a; order = %v", names[0], names)
	}
	if names[len(names)-1] != "d" {
		t.Errorf("last module = %q, want d; order = %v", names[len(names)-1], names)
	}
	pos := positionMap(names)
	if pos["b"] > pos["d"] || pos["c"] > pos["d"] {
		t.Errorf("d must come after both b and c; order = %v", names)
	}
}

func TestRegistryDuplicateDependenciesDeduped(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("a"))
	// A module that lists the same dependency multiple times must still
	// reach inDegree 0 and appear in the order.
	r.MustAdd(newTestModule("b", "a", "a", "a"))

	mods, err := r.Modules()
	if err != nil {
		t.Fatalf("Modules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b"})
}

func TestRegistryDetectsCycle(t *testing.T) {
	r := NewRegistry()
	// Bypass Add, which rejects cycles, and build a cycle directly so the
	// defensive check inside Modules() can be exercised.
	r.modules["a"] = newTestModule("a", "b")
	r.modules["b"] = newTestModule("b", "a")
	r.dirty = true

	if _, err := r.Modules(); err == nil {
		t.Fatal("Modules() with cycle = nil, want error")
	}
}

func TestRegistryOrderCacheInvalidation(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("a"))

	first, err := r.Modules()
	if err != nil {
		t.Fatalf("first Modules(): %v", err)
	}
	assertNames(t, namesOf(first), []string{"a"})

	// Adding a dependent invalidates the cached order.
	r.MustAdd(newTestModule("b", "a"))
	second, err := r.Modules()
	if err != nil {
		t.Fatalf("second Modules(): %v", err)
	}
	assertNames(t, namesOf(second), []string{"a", "b"})
}

func TestRegistryNames(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("a"))
	r.MustAdd(newTestModule("b", "a"))

	names, err := r.Names()
	if err != nil {
		t.Fatalf("Names(): %v", err)
	}
	assertNames(t, names, []string{"a", "b"})
}

func TestRegistryConcurrentReads(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("a"))
	r.MustAdd(newTestModule("b", "a"))

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_, _ = r.Modules()
				_ = r.Get("a")
				_ = r.Has("b")
				_ = r.Len()
			}
		}()
	}
	wg.Wait()
}

func TestDefaultRegistryFunctions(t *testing.T) {
	// DefaultRegistry is a package-level singleton; snapshot and restore so
	// this test does not pollute others.
	orig := DefaultRegistry
	DefaultRegistry = NewRegistry()
	defer func() { DefaultRegistry = orig }()

	if err := Register(newTestModule("a")); err != nil {
		t.Fatalf("Register(a): %v", err)
	}
	mods, err := RegisteredModules()
	if err != nil {
		t.Fatalf("RegisteredModules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a"})

	MustRegister(newTestModule("b", "a"))
	mods, err = RegisteredModules()
	if err != nil {
		t.Fatalf("RegisteredModules() after MustRegister: %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b"})
}
