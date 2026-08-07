// Settings read/modify/write helpers, kept beside the Settings type so the
// pruning rules that keep config.json minimal live with the shape they prune.

package config

// ReadSettings returns the persisted settings, or the zero value when the
// config has none.
func ReadSettings() Settings {
	c := Read()
	if c.Settings == nil {
		return Settings{}
	}
	return *c.Settings
}

// WriteSettings persists settings back to config.json, pruning empty nested
// objects (and the whole `settings` key) so a fully-cleared configuration
// leaves no empty scaffolding behind — matching how the TS dropped settings on
// a full reset.
//
// The rest of the document is preserved from a read taken inside the write
// lock, so a settings write concurrent with an auth write cannot drop the
// workspace the other one just added.
func WriteSettings(s Settings) error {
	return Update(func(c *Config) error {
		c.Settings = pruneSettings(s)
		return nil
	})
}

// UpdateSettings applies mutate to the persisted settings and saves the result,
// with the read and the write under one lock. `config set page_size` and
// `config set max_depth` running at once would otherwise each start from the
// same snapshot and one of the two values would be lost.
func UpdateSettings(mutate func(s *Settings)) error {
	return Update(func(c *Config) error {
		s := Settings{}
		if c.Settings != nil {
			s = *c.Settings
		}
		mutate(&s)
		c.Settings = pruneSettings(s)
		return nil
	})
}

// pruneSettings drops empty truncation/ai sub-objects and returns nil when no
// setting carries a value, so `settings` disappears from the file entirely.
func pruneSettings(s Settings) *Settings {
	if s.Truncation != nil && *s.Truncation == (Truncation{}) {
		s.Truncation = nil
	}
	if s.AI != nil && *s.AI == (AISettings{}) {
		s.AI = nil
	}
	if s == (Settings{}) {
		return nil
	}
	return &s
}
