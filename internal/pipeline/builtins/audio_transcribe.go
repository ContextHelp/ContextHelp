package builtins

func init() {
	MustRegister("audio.transcribe", Def{
		Description: "Audio transcription pipeline",
		Extensions:  []string{".mp3", ".wav", ".ogg", ".flac", ".m4a"},
		Steps:       []string{"filereader", "formatdetector", "audio_transcriber", "speaker_diarizer", "timestamp_aligner", "sectioner", "tagger", "doc_language", "entity_extractor", "entity_resolver", "claim_extractor", "embedding"},
		Providers:   []string{"transcription"},
	})
}
