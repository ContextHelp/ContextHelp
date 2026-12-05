package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Collection kinds. The set is open (a later kind is a new constant and a
// new case in ValidateKind); a kind is a lower-case identifier.
const (
	// CollectionKindFeed is the collection a feed subscription owns;
	// its FeedID is set and unique.
	CollectionKindFeed = "feed"
	// CollectionKindSelection is a hand-picked set of items; it has no
	// feed.
	CollectionKindSelection = "selection"
)

// Collection media. The medium names what the items are; it is a closed set
// (a later medium is a new constant and a new case in ValidateMedium).
const (
	// MediumFeed is the medium of a feed whose items are not known to be
	// podcast episodes or videos; it is the default.
	MediumFeed = "feed"
	// MediumPodcast is a podcast feed's episodes.
	MediumPodcast = "podcast"
	// MediumYouTube is a YouTube channel or playlist's videos.
	MediumYouTube = "youtube"
)

// DefaultCollectionMedium is the medium a collection created without one
// carries: whoever creates a collection states its medium, or derives it
// (MediumForFeedURL).
const DefaultCollectionMedium = MediumFeed

// ErrInvalidSettings wraps every refusal of a collection settings value.
var ErrInvalidSettings = errors.New("invalid collection settings")

// ErrInvalidCollection wraps every other refusal of a collection or item
// value (kind, medium, missing keys).
var ErrInvalidCollection = errors.New("invalid collection value")

var (
	pipelineNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	languageTagRE  = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,3}$`)
	kindRE         = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

// CollectionSettings are a collection's settings, stored as one JSON
// object. A zero field is unset: the pipeline falls back to the item
// default, and language falls back to auto-detection.
type CollectionSettings struct {
	// Pipeline overrides the pipeline each item of the collection runs.
	Pipeline string `json:"pipeline,omitempty"`
	// Language overrides the BCP-47 language hint for items in the collection.
	Language string `json:"language,omitempty"`
}

// Validate is the single place settings values are checked: the service
// calls it before any write, and no store re-checks.
func (s CollectionSettings) Validate() error {
	if s.Pipeline != "" && !pipelineNameRE.MatchString(s.Pipeline) {
		return fmt.Errorf("%w: pipeline %q is not a pipeline name", ErrInvalidSettings, s.Pipeline)
	}
	if s.Language != "" && !languageTagRE.MatchString(s.Language) {
		return fmt.Errorf("%w: language %q is not a valid language tag", ErrInvalidSettings, s.Language)
	}
	return nil
}

// CollectionSettingsPatch changes some settings and leaves the rest: a nil
// field is kept, an empty string clears the setting.
type CollectionSettingsPatch struct {
	Pipeline *string
	Language *string
}

// Empty reports whether the patch changes nothing.
func (p CollectionSettingsPatch) Empty() bool {
	return p.Pipeline == nil && p.Language == nil
}

// Apply returns s with the patch's fields set.
func (p CollectionSettingsPatch) Apply(s CollectionSettings) CollectionSettings {
	if p.Pipeline != nil {
		s.Pipeline = *p.Pipeline
	}
	if p.Language != nil {
		s.Language = *p.Language
	}
	return s
}

// ParseCollectionSettings decodes the stored JSON object. Empty input is
// the zero value; a key that is not a setting is refused.
func ParseCollectionSettings(raw []byte) (CollectionSettings, error) {
	var s CollectionSettings
	if len(bytes.TrimSpace(raw)) == 0 {
		return s, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return CollectionSettings{}, fmt.Errorf("%w: %w", ErrInvalidSettings, err)
	}
	return s, nil
}

// JSON encodes the settings for storage; the zero value is "{}".
func (s CollectionSettings) JSON() string {
	b, err := json.Marshal(s)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// Collection is a named set of items: a feed's items or a hand-picked
// selection. ProfileID is the profile of its items' objects.
type Collection struct {
	ID        string             `json:"id"`
	ProfileID string             `json:"profile_id"`
	Kind      string             `json:"kind"`
	Name      string             `json:"name"`
	Medium    string             `json:"medium"`
	FeedID    string             `json:"feed_id,omitempty"`
	Settings  CollectionSettings `json:"settings"`
	CreatedAt time.Time          `json:"created_at"`
	UpdatedAt time.Time          `json:"updated_at"`
}

// ValidateMedium refuses a medium outside the set; empty is the default.
func (c *Collection) ValidateMedium() error {
	switch c.Medium {
	case "", MediumFeed, MediumPodcast, MediumYouTube:
		return nil
	}
	return fmt.Errorf("%w: medium %q must be %s, %s or %s", ErrInvalidCollection, c.Medium, MediumFeed, MediumPodcast, MediumYouTube)
}

// MediumForFeedURL is the medium a feed URL names: MediumYouTube for the
// official YouTube feed form (youtube.com/feeds/videos.xml), MediumFeed
// for anything else. It does not resolve channel or video URLs.
func MediumForFeedURL(feedURL string) string {
	u, err := url.Parse(strings.TrimSpace(feedURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return MediumFeed
	}
	if host := strings.ToLower(u.Hostname()); (host == "youtube.com" || host == "www.youtube.com") && u.Path == "/feeds/videos.xml" {
		return MediumYouTube
	}
	return MediumFeed
}

// ValidateKind refuses an unknown kind and a feed link that does not fit
// the kind: a feed collection names its feed, a selection has none.
func (c *Collection) ValidateKind() error {
	if !kindRE.MatchString(c.Kind) {
		return fmt.Errorf("%w: kind %q", ErrInvalidCollection, c.Kind)
	}
	switch c.Kind {
	case CollectionKindFeed:
		if c.FeedID == "" {
			return fmt.Errorf("%w: a feed collection needs its feed", ErrInvalidCollection)
		}
	case CollectionKindSelection:
		if c.FeedID != "" {
			return fmt.Errorf("%w: a selection has no feed", ErrInvalidCollection)
		}
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidCollection, c.Kind)
	}
	return nil
}

// CollectionFilter selects collections. Empty fields match all.
type CollectionFilter struct {
	ProfileID string
	Kind      string
	Limit     int
	Offset    int
}

// CollectionItem is the membership of one object in one collection.
// ItemKey is the object's identity within the collection (youtube:<id>,
// rss:<hash>); Home marks the collection whose settings shape the item.
type CollectionItem struct {
	CollectionID string    `json:"collection_id"`
	ObjectID     string    `json:"object_id"`
	ItemKey      string    `json:"item_key"`
	Home         bool      `json:"home"`
	Position     int       `json:"position"`
	AddedAt      time.Time `json:"added_at"`
}

// CollectionStore persists collections and their items. Every method is
// owner-only.
type CollectionStore interface {
	// Create inserts c (ID set by the caller; CreatedAt and UpdatedAt are
	// set here). A second collection for one feed is ErrAlreadyExists.
	Create(ctx context.Context, c *Collection) error
	// CreateFeedCollection is Create for a feed collection that checks, in
	// the same transaction, that its feed still exists: ErrNotFound when
	// it does not, so a feed deleted while its collection is being made
	// cannot leave one behind.
	CreateFeedCollection(ctx context.Context, c *Collection) error
	// Get returns the collection, or ErrNotFound.
	Get(ctx context.Context, id string) (*Collection, error)
	// GetByFeed returns the collection of a feed, or ErrNotFound.
	GetByFeed(ctx context.Context, feedID string) (*Collection, error)
	// List returns collections newest first.
	List(ctx context.Context, f CollectionFilter) ([]*Collection, error)
	// UpdateSettings replaces the settings, or ErrNotFound.
	UpdateSettings(ctx context.Context, id string, s CollectionSettings) error
	// PatchSettings applies the patch to the stored settings in one
	// transaction and returns the result, so concurrent patches of
	// different keys all land. The values are not validated here.
	PatchSettings(ctx context.Context, id string, p CollectionSettingsPatch) (CollectionSettings, error)
	// Delete removes the collection and its items; ErrNotFound when there
	// is no such collection.
	Delete(ctx context.Context, id string) error

	// AddItem links an object to a collection and reports whether it
	// added a row: the same (collection, item key) with the same object
	// is a no-op (false); another object under the key is
	// ErrAlreadyExists. A Position of 0 or less appends.
	AddItem(ctx context.Context, it *CollectionItem) (bool, error)
	// RemoveItem unlinks the item key and returns the object it named,
	// or ErrNotFound.
	RemoveItem(ctx context.Context, collectionID, itemKey string) (objectID string, err error)
	// ListItems returns a collection's items by position.
	ListItems(ctx context.Context, collectionID string, limit, offset int) ([]*CollectionItem, error)
}
