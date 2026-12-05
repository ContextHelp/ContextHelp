package config

// DefaultFeedsEnclosureMaxBytes is the default maximum byte size of a single
// podcast or feed media enclosure download (500 MB, 524,288,000 bytes).
const DefaultFeedsEnclosureMaxBytes int64 = 524288000

// FeedsConfig configures RSS, Atom, and podcast feed ingestion limits.
type FeedsConfig struct {
	// EnclosureMaxBytes caps the byte size of one downloaded media enclosure.
	// 0 selects DefaultFeedsEnclosureMaxBytes (500 MB). Negative values are
	// refused by Validate.
	EnclosureMaxBytes int64 `mapstructure:"enclosure_max_bytes" yaml:"enclosure_max_bytes"`
}

// EffectiveEnclosureMaxBytes returns EnclosureMaxBytes when positive, or
// DefaultFeedsEnclosureMaxBytes when unset (0).
func (c FeedsConfig) EffectiveEnclosureMaxBytes() int64 {
	if c.EnclosureMaxBytes > 0 {
		return c.EnclosureMaxBytes
	}
	return DefaultFeedsEnclosureMaxBytes
}
