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
	"fmt"
	"sync"
)

// Registry holds registered modules and resolves their initialization order.
// Modules are stored by name; duplicate names are rejected.
type Registry struct {
	mu      sync.RWMutex
	modules map[string]Module
	order   []string // cached topological order, invalidated on Add
	dirty   bool
}

// NewRegistry creates an empty module registry.
func NewRegistry() *Registry {
	return &Registry{
		modules: make(map[string]Module),
		dirty:   true,
	}
}

// Add registers a module. It rejects:
//   - a nil module
//   - a module whose Name() is empty
//   - a duplicate name
//
// Add does not validate dependencies and does not sort. Go init() functions
// run in unspecified order, so a module may legitimately be added before
// the modules it depends on. Dependency validation and topological ordering
// are deferred to SortedModules, which is called once from main after all
// modules have been registered.
func (r *Registry) Add(m Module) error {
	if m == nil {
		return fmt.Errorf("cannot register nil module")
	}
	name := m.Name()
	if name == "" {
		return fmt.Errorf("module name must not be empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.modules[name]; exists {
		return fmt.Errorf("module %q already registered", name)
	}

	r.modules[name] = m
	r.dirty = true
	return nil
}

// MustAdd is Add with panic on error, for use in init paths.
func (r *Registry) MustAdd(m Module) {
	if err := r.Add(m); err != nil {
		panic(fmt.Sprintf("register module %v: %v", m, err))
	}
}

// Get returns the module registered under name, or nil if absent.
func (r *Registry) Get(name string) Module {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.modules[name]
}

// Has reports whether a module with the given name is registered.
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.modules[name]
	return ok
}

// Len returns the number of registered modules.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.modules)
}

// Modules returns all registered modules in unspecified order. Use
// SortedModules when dependency order matters.
func (r *Registry) Modules() []Module {
	r.mu.RLock()
	defer r.mu.RUnlock()

	mods := make([]Module, 0, len(r.modules))
	for _, m := range r.modules {
		mods = append(mods, m)
	}
	return mods
}

// SortedModules validates dependencies and returns all registered modules in
// dependency order: every module appears after all of its dependencies.
// The returned slice is a copy; the caller may retain or modify it freely.
//
// It returns an error when:
//   - a module depends on a name that is not registered
//   - a dependency cycle exists
//
// Call it once from main after all modules have been added; it is the point
// where the dependency graph is checked and ordered. The result is cached
// until the next Add.
func (r *Registry) SortedModules() ([]Module, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.dirty && r.order != nil {
		return r.snapshotLocked(), nil
	}

	order, err := r.topologicalOrderLocked()
	if err != nil {
		return nil, err
	}
	r.order = order
	r.dirty = false
	return r.snapshotLocked(), nil
}

// Names returns module names in dependency order. It is equivalent to
// SortedModules followed by extracting Name() from each module.
func (r *Registry) Names() ([]string, error) {
	mods, err := r.SortedModules()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(mods))
	for i, m := range mods {
		names[i] = m.Name()
	}
	return names, nil
}

// snapshotLocked converts the cached name order into a Module slice.
// Caller must hold r.mu.
func (r *Registry) snapshotLocked() []Module {
	mods := make([]Module, 0, len(r.order))
	for _, name := range r.order {
		mods = append(mods, r.modules[name])
	}
	return mods
}

// topologicalOrderLocked computes a Kahn topological order over the
// registered module graph. Edges point from a module to the modules it
// depends on; a node is emitted only after all its dependencies.
//
// This is where dependency validation happens. Add no longer checks
// dependencies, so a missing dependency is reported here.
// Caller must hold r.mu.
func (r *Registry) topologicalOrderLocked() ([]string, error) {
	// inDegree[name] = number of unresolved dependencies of name.
	inDegree := make(map[string]int, len(r.modules))
	// dependents[dep] = modules that depend on dep.
	dependents := make(map[string][]string, len(r.modules))

	for name, m := range r.modules {
		deps := m.Dependencies()
		// Deduplicate dependencies so a module listing the same dep twice
		// does not inflate its inDegree.
		seen := make(map[string]bool, len(deps))
		unique := make([]string, 0, len(deps))
		for _, d := range deps {
			if seen[d] {
				continue
			}
			seen[d] = true
			unique = append(unique, d)
		}
		inDegree[name] = len(unique)
		for _, d := range unique {
			if d == name {
				return nil, fmt.Errorf("module %q depends on itself", name)
			}
			if _, ok := r.modules[d]; !ok {
				return nil, fmt.Errorf("module %q depends on unregistered module %q", name, d)
			}
			dependents[d] = append(dependents[d], name)
		}
	}

	// Nodes with no dependencies are ready first.
	ready := make([]string, 0)
	for name, deg := range inDegree {
		if deg == 0 {
			ready = append(ready, name)
		}
	}

	order := make([]string, 0, len(r.modules))
	for len(ready) > 0 {
		name := ready[0]
		ready = ready[1:]
		order = append(order, name)

		for _, dep := range dependents[name] {
			inDegree[dep]--
			if inDegree[dep] == 0 {
				ready = append(ready, dep)
			}
		}
	}

	if len(order) != len(r.modules) {
		// Remaining nodes form at least one cycle.
		var cyclic []string
		for name, deg := range inDegree {
			if deg > 0 {
				cyclic = append(cyclic, name)
			}
		}
		return nil, fmt.Errorf("dependency cycle detected among modules: %v", cyclic)
	}

	return order, nil
}

// DefaultRegistry is the process-wide registry. Applications may also create
// isolated Registry instances for testing.
var DefaultRegistry = NewRegistry()

// Register adds a module to DefaultRegistry without sorting or dependency
// validation. Call SortedRegisteredModules once from main after all modules
// have been registered.
func Register(m Module) error {
	return DefaultRegistry.Add(m)
}

// MustRegister adds a module to DefaultRegistry and panics on error.
func MustRegister(m Module) {
	DefaultRegistry.MustAdd(m)
}

// SortedRegisteredModules returns all modules in DefaultRegistry in
// dependency order. It is the main-function entry point: call it after all
// init-time registration is done to validate dependencies and obtain the
// ordered module list.
func SortedRegisteredModules() ([]Module, error) {
	return DefaultRegistry.SortedModules()
}

// RegisteredModules is kept for compatibility with earlier call sites.
// It delegates to SortedRegisteredModules, so the returned list is in
// dependency order.
func RegisteredModules() ([]Module, error) {
	return DefaultRegistry.SortedModules()
}
