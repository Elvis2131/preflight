package providers

import "fmt"

// UntriedLocally is a resource type the generator writes that nobody has created in the local AWS yet. When the local AWS
// refuses one, that says nothing about the design, so a local run leaves it out by name and goes on. Take the entry away
// when a run on GitHub has shown that the type works there.
type UntriedLocally struct {
	Type string `yaml:"type"`
	// Name is what a person calls it, after "without": "its listener". Empty for the service itself.
	Name string `yaml:"name,omitempty"`
	// Why says what is known.
	Why string `yaml:"why"`
}

func (m ResourceMapping) validateUntriedLocally() error {
	for _, u := range m.UntriedLocally {
		if u.Type == "" || u.Why == "" || (u.Name == "") != (u.Type == m.ResourceType) {
			return fmt.Errorf("mapping %s: untried_locally %q requires type and why, and a name when it is not the service itself", m.ResourceType, u.Type)
		}
	}
	return nil
}

// UntriedLocally lists every type of the registry that nobody has created in the local AWS yet, by type.
func (r Registry) UntriedLocally() map[string]UntriedLocally {
	out := map[string]UntriedLocally{}
	for _, m := range r {
		for _, u := range m.UntriedLocally {
			out[u.Type] = u
		}
	}
	return out
}
