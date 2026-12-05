package builtins

func init() {
	MustRegister("podcast.local", Def{
		Description: "Local podcast episode audio enclosure fetch and transcription pipeline",
		Steps:       []string{"enclosure_fetcher", "audio_transcriber", "speaker_diarizer", "timestamp_aligner", "sectioner", "tagger", "embedding"},
		Providers:   []string{"transcription"},
	})
}
