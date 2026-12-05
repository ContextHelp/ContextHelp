package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEffectiveItemsMergesGlobalExclude(t *testing.T) {
	tc := TopicsConfig{
		RequireTags: []string{"shareable"},
		Exclude:     TopicExclude{Profiles: []string{"client"}, Sources: []string{"stdin"}, Classes: []string{"personal"}},
		Items: []TopicConfig{
			{Slug: "a"},
			{Slug: "b", RequireTags: []string{"shareable", "reviewed"}, Exclude: TopicExclude{Profiles: []string{"client", "work"}, Tags: []string{"school"}}},
		},
	}
	got := tc.EffectiveItems()
	assert.Equal(t, TopicExclude{Profiles: []string{"client"}, Sources: []string{"stdin"}, Classes: []string{"personal"}}, got[0].Exclude)
	assert.Equal(t, TopicExclude{Profiles: []string{"client", "work"}, Sources: []string{"stdin"}, Classes: []string{"personal"}, Tags: []string{"school"}}, got[1].Exclude)
	assert.Equal(t, []string{"shareable"}, got[0].RequireTags)
	assert.Equal(t, []string{"shareable", "reviewed"}, got[1].RequireTags)
	assert.Empty(t, tc.Items[0].RequireTags)
	assert.Empty(t, tc.Items[0].Exclude.Profiles, "the declared items are not mutated")
}

func TestValidateTopicsExclude(t *testing.T) {
	cfg := func(e TopicExclude) *Config {
		c := &Config{}
		c.Server.Topics.Items = []TopicConfig{{Slug: "a"}}
		c.Server.Topics.Exclude = e
		return c
	}
	assert.Empty(t, validateTopics(cfg(TopicExclude{Profiles: []string{"client"}, Sources: []string{"watch:generic:x"}, Classes: []string{"personal"}, Tags: []string{"school:gulli"}})))
	for name, e := range map[string]TopicExclude{
		"quote in profile": {Profiles: []string{`a"b`}},
		"empty source":     {Sources: []string{""}},
		"newline in tag":   {Tags: []string{"a\nb"}},
		"bad class":        {Classes: []string{"Not A Class"}},
	} {
		assert.NotEmpty(t, validateTopics(cfg(e)), name)
	}
	c := cfg(TopicExclude{})
	c.Server.Topics.RequireTags = []string{`a"b`}
	assert.NotEmpty(t, validateTopics(c), "require_tags values are checked")
	c = cfg(TopicExclude{})
	c.Server.Topics.Items[0].Exclude = TopicExclude{Sources: []string{`x'y`}}
	assert.NotEmpty(t, validateTopics(c), "per-topic values are checked too")
}
