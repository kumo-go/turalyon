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
func (m *testModule) Controllers() []Controller       { return nil }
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

// ============================================================================
// Add: only nil / empty name / duplicate checks. Dependencies are NOT
// validated here, because init() registration order is unspecified.
// ============================================================================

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
}

// TestRegistryAddAcceptsUnresolvedDependencies verifies that Add no longer
// validates dependencies. A module may be added before the modules it
// depends on, because init() order is unspecified.
func TestRegistryAddAcceptsUnresolvedDependencies(t *testing.T) {
	r := NewRegistry()
	// b depends on a, but a is not registered yet.
	if err := r.Add(newTestModule("b", "a")); err != nil {
		t.Fatalf("Add(b depending on unregistered a): %v", err)
	}
	if err := r.Add(newTestModule("a")); err != nil {
		t.Fatalf("Add(a): %v", err)
	}

	mods, err := r.SortedModules()
	if err != nil {
		t.Fatalf("SortedModules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b"})
}

// ============================================================================
// SortedModules: dependency validation + topological order.
// ============================================================================

func TestRegistrySortedModulesTopologicalOrder(t *testing.T) {
	r := NewRegistry()
	// Chain: a <- b <- c (b depends on a, c depends on b).
	// Added out of order to prove Add does not require dependency-first.
	r.MustAdd(newTestModule("c", "b"))
	r.MustAdd(newTestModule("b", "a"))
	r.MustAdd(newTestModule("a"))

	mods, err := r.SortedModules()
	if err != nil {
		t.Fatalf("SortedModules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b", "c"})
}

func TestRegistryDiamondDependency(t *testing.T) {
	r := NewRegistry()
	// Diamond: b and c depend on a; d depends on b and c.
	r.MustAdd(newTestModule("d", "b", "c"))
	r.MustAdd(newTestModule("b", "a"))
	r.MustAdd(newTestModule("c", "a"))
	r.MustAdd(newTestModule("a"))

	mods, err := r.SortedModules()
	if err != nil {
		t.Fatalf("SortedModules(): %v", err)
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

	mods, err := r.SortedModules()
	if err != nil {
		t.Fatalf("SortedModules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b"})
}

func TestRegistrySortedModulesMissingDependency(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("b", "missing"))

	if _, err := r.SortedModules(); err == nil {
		t.Fatal("SortedModules() with missing dependency = nil, want error")
	}
}

func TestRegistrySortedModulesEmptyDependencyName(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("a", ""))

	if _, err := r.SortedModules(); err == nil {
		t.Fatal("SortedModules() with empty dependency name = nil, want error")
	}
}

func TestRegistrySortedModulesSelfDependency(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("c", "c"))

	if _, err := r.SortedModules(); err == nil {
		t.Fatal("SortedModules() with self dependency = nil, want error")
	}
}

func TestRegistryDetectsCycle(t *testing.T) {
	r := NewRegistry()
	// Add no longer rejects cycles, so register both and let SortedModules
	// detect the cycle.
	r.MustAdd(newTestModule("a", "b"))
	r.MustAdd(newTestModule("b", "a"))

	if _, err := r.SortedModules(); err == nil {
		t.Fatal("SortedModules() with cycle = nil, want error")
	}
}

func TestRegistrySortedModulesCacheInvalidation(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("a"))

	first, err := r.SortedModules()
	if err != nil {
		t.Fatalf("first SortedModules(): %v", err)
	}
	assertNames(t, namesOf(first), []string{"a"})

	// Adding a dependent invalidates the cached order.
	r.MustAdd(newTestModule("b", "a"))
	second, err := r.SortedModules()
	if err != nil {
		t.Fatalf("second SortedModules(): %v", err)
	}
	assertNames(t, namesOf(second), []string{"a", "b"})
}

// TestRegistrySortedModulesResolvesDependencyAfterLaterAdd verifies that a
// failed SortedModules (missing dependency) can succeed after the missing
// module is added, because Add invalidates the cache.
func TestRegistrySortedModulesResolvesDependencyAfterLaterAdd(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("b", "a"))

	if _, err := r.SortedModules(); err == nil {
		t.Fatal("first SortedModules() with missing dependency = nil, want error")
	}

	r.MustAdd(newTestModule("a"))
	mods, err := r.SortedModules()
	if err != nil {
		t.Fatalf("second SortedModules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b"})
}

// ============================================================================
// Modules(): unordered list, no error.
// ============================================================================

func TestRegistryModulesUnordered(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("a"))
	r.MustAdd(newTestModule("b", "a"))
	r.MustAdd(newTestModule("c", "b"))

	mods := r.Modules()
	if len(mods) != 3 {
		t.Fatalf("Modules() len = %d, want 3", len(mods))
	}
	seen := make(map[string]bool, len(mods))
	for _, m := range mods {
		seen[m.Name()] = true
	}
	for _, name := range []string{"a", "b", "c"} {
		if !seen[name] {
			t.Errorf("Modules() missing %q", name)
		}
	}
}

// ============================================================================
// Names(): dependency-ordered names.
// ============================================================================

func TestRegistryNames(t *testing.T) {
	r := NewRegistry()
	r.MustAdd(newTestModule("b", "a"))
	r.MustAdd(newTestModule("a"))

	names, err := r.Names()
	if err != nil {
		t.Fatalf("Names(): %v", err)
	}
	assertNames(t, names, []string{"a", "b"})
}

// ============================================================================
// Concurrency.
// ============================================================================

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
				_, _ = r.SortedModules()
				_ = r.Modules()
				_ = r.Get("a")
				_ = r.Has("b")
				_ = r.Len()
			}
		}()
	}
	wg.Wait()
}

// ============================================================================
// DefaultRegistry package-level helpers.
// ============================================================================

func TestDefaultRegistryFunctions(t *testing.T) {
	// DefaultRegistry is a package-level singleton; snapshot and restore so
	// this test does not pollute others.
	orig := DefaultRegistry
	DefaultRegistry = NewRegistry()
	defer func() { DefaultRegistry = orig }()

	if err := Register(newTestModule("b", "a")); err != nil {
		t.Fatalf("Register(b): %v", err)
	}
	if err := Register(newTestModule("a")); err != nil {
		t.Fatalf("Register(a): %v", err)
	}

	mods, err := SortedRegisteredModules()
	if err != nil {
		t.Fatalf("SortedRegisteredModules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b"})

	// RegisteredModules is the compatibility alias for SortedRegisteredModules.
	mods, err = RegisteredModules()
	if err != nil {
		t.Fatalf("RegisteredModules(): %v", err)
	}
	assertNames(t, namesOf(mods), []string{"a", "b"})
}

func TestDefaultRegistryMustRegisterPanics(t *testing.T) {
	orig := DefaultRegistry
	DefaultRegistry = NewRegistry()
	defer func() { DefaultRegistry = orig }()

	MustRegister(newTestModule("a"))
	defer func() {
		if recover() == nil {
			t.Error("MustRegister(duplicate) did not panic")
		}
	}()
	MustRegister(newTestModule("a"))
}
