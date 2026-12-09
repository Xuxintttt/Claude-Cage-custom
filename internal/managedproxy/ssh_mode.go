package managedproxy

import (
	"errors"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"

	"go.yaml.in/yaml/v3"
)

// Normalize only this SSH option, matching the core's underscore aliases and
// weak integer-to-bool conversion. JSON round trips legacy integers as float64.
func normalizeSSHModeConfig(config map[string]any, fromJSON bool) error {
	if err := normalizeImportKeys(config, "client-per-connection"); err != nil {
		return err
	}
	value, exists := config["client-per-connection"]
	if !exists {
		return nil
	}
	if _, ok := value.(bool); ok {
		return nil
	}
	raw := reflect.ValueOf(value)
	if raw.IsValid() {
		switch raw.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			config["client-per-connection"] = raw.Int() != 0
			return nil
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			config["client-per-connection"] = raw.Uint() != 0
			return nil
		case reflect.Float64:
			n := raw.Float()
			if fromJSON && !math.IsNaN(n) && !math.IsInf(n, 0) && math.Trunc(n) == n {
				config["client-per-connection"] = n != 0
				return nil
			}
		}
	}
	return errors.New("SSH client-per-connection 需要布尔值或整数")
}

// SSHMode returns only the public mode, never authentication or server data.
func (s Store) SSHMode(n Node, draft bool) string {
	if n.Type != "ssh" {
		return ""
	}
	independent, _ := n.Config["client-per-connection"].(bool)
	if value, ok := s.SSHModeOverrides[n.ID]; ok {
		independent = value
	}
	if draft {
		if value, ok := s.SSHModeDrafts[n.ID]; ok {
			independent = value
		}
	}
	if independent {
		return "independent"
	}
	return "shared"
}

func (s Store) SSHModePending(n Node) bool {
	return n.Type == "ssh" && s.SSHMode(n, true) != s.SSHMode(n, false)
}

func (s Store) HasSSHModeDrafts() bool {
	for _, src := range s.Sources {
		for _, n := range src.Nodes {
			if s.SSHModePending(n) {
				return true
			}
		}
	}
	return false
}

// PruneSSHModeSettings retires preferences when a node disappears or stops
// being SSH. A later same-source, same-name SSH node starts with its own
// imported default. Rebuild maps so a candidate cannot mutate a previous
// store's settings through a shallow copy during validation or rollback.
func (s *Store) PruneSSHModeSettings() {
	live := make(map[string]bool)
	for _, src := range s.Sources {
		for _, n := range src.Nodes {
			if n.Type == "ssh" {
				live[n.ID] = true
			}
		}
	}
	retain := func(settings map[string]bool) map[string]bool {
		var kept map[string]bool
		for id, mode := range settings {
			if live[id] {
				if kept == nil {
					kept = make(map[string]bool)
				}
				kept[id] = mode
			}
		}
		return kept
	}
	s.SSHModeOverrides = retain(s.SSHModeOverrides)
	s.SSHModeDrafts = retain(s.SSHModeDrafts)
}

// SetSSHModeDraft requires both source and node IDs, so identical display names
// in different subscriptions cannot inherit one another's preference.
func (s *Store) SetSSHModeDraft(sourceID, nodeID, mode string) error {
	if mode != "shared" && mode != "independent" {
		return errors.New("SSH 连接方式应为共享连接或独立连接")
	}
	for _, src := range s.Sources {
		if src.ID != sourceID {
			continue
		}
		for _, n := range src.Nodes {
			if n.ID != nodeID {
				continue
			}
			if n.Type != "ssh" {
				return errors.New("此选项仅适用于 SSH 节点")
			}
			s.SSHModeDrafts = maps.Clone(s.SSHModeDrafts)
			if mode == s.SSHMode(n, false) {
				delete(s.SSHModeDrafts, nodeID)
			} else {
				if s.SSHModeDrafts == nil {
					s.SSHModeDrafts = map[string]bool{}
				}
				s.SSHModeDrafts[nodeID] = mode == "independent"
			}
			return nil
		}
	}
	return errors.New("所选来源中的节点已不存在，请刷新列表")
}

// ApplySSHModeDrafts is called only by explicit select/route/restart operations.
// The existing apply transaction restores the saved drafts if starting fails.
func (s *Store) ApplySSHModeDrafts() {
	s.SSHModeOverrides = maps.Clone(s.SSHModeOverrides)
	for _, src := range s.Sources {
		for _, n := range src.Nodes {
			if n.Type != "ssh" {
				continue
			}
			if value, ok := s.SSHModeDrafts[n.ID]; ok {
				if s.SSHModeOverrides == nil {
					s.SSHModeOverrides = map[string]bool{}
				}
				s.SSHModeOverrides[n.ID] = value
			}
		}
	}
	s.SSHModeDrafts = nil
}

// RuntimeSSHModes reads the generated core configuration, not the saved draft.
// Callers must separately establish that this profile's core is running.
func RuntimeSSHModes(profile string) map[string]string {
	data, err := os.ReadFile(filepath.Join(Dir(profile), "config.yaml"))
	if err != nil || len(data) > maxStoreSize {
		return nil
	}
	var config struct {
		Proxies []struct {
			Name        string `yaml:"name"`
			Type        string `yaml:"type"`
			Independent bool   `yaml:"client-per-connection"`
		} `yaml:"proxies"`
	}
	if yaml.Unmarshal(data, &config) != nil {
		return nil
	}
	modes := map[string]string{}
	for _, n := range config.Proxies {
		if n.Type == "ssh" {
			modes[n.Name] = "shared"
			if n.Independent {
				modes[n.Name] = "independent"
			}
		}
	}
	return modes
}
