package builtins

func init() {
	MustRegister("youtube.captions", Def{
		Description: "Local YouTube WebVTT caption fetch and timed transcript pipeline",
		Steps:       []string{"youtube_captions", "sectioner", "tagger", "doc_language", "entity_extractor", "entity_resolver", "claim_extractor", "embedding"},
	})
}
