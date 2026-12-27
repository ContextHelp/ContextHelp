package steps

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// What a step takes for media must be what ffmpeg and the speech tools
// will take it for.
func TestMediaExt(t *testing.T) {
	box := func(typ, body string) string {
		return string([]byte{0, 0, 0, byte(8 + len(body))}) + typ + body
	}
	frame := "\xff\xfb\x90\x00"
	playlist := "#EXTM3U\n#EXTINF:1,\nfile:///nowhere/marker.ts\n"
	manifest := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011"></MPD>`
	id3 := func(flags byte, size, body string) string { return "ID3\x04\x00" + string(flags) + size + body }
	for name, tc := range map[string]struct{ data, want string }{
		"ftyp":             {box("ftyp", "isom"), ".mp4"},
		"moov":             {box("moov", "abcd"), ".mp4"},
		"wide then mdat":   {box("wide", "") + box("mdat", "abcd"), ".mp4"},
		"free then moov":   {box("free", "xx") + box("moov", ""), ".mp4"},
		"mdat to end":      {"\x00\x00\x00\x00mdatabcd", ".mp4"},
		"comment as free":  {"<!--free-->" + manifest, ""},
		"text as skip":     {"<!--skip-->" + manifest, ""},
		"text as wide":     {"<!--wide-->" + manifest, ""},
		"text as ftyp":     {"<!--ftyp-->" + manifest, ""},
		"free only":        {box("free", "xx"), ""},
		"free then text":   {box("free", "") + manifest, ""},
		"oversized box":    {"\x00\x00\x10\x00ftypisom", ""},
		"undersized box":   {"\x00\x00\x00\x04ftypisom", ""},
		"id3 mp3":          {id3(0, "\x00\x00\x00\x00", frame), ".mp3"},
		"id3 footer mp3":   {id3(0x10, "\x00\x00\x00\x00", "3DI\x04\x00\x10\x00\x00\x00\x00"+frame), ".mp3"},
		"footer hides hls": {id3(0x10, "\x00\x00\x00\x00", frame+"\x00\x00\x00\x00\x00\x00"+playlist), ""},
		"high size bit":    {id3(0, "\x80\x00\x00\x00", frame+playlist), ""},
		"two id3 tags":     {id3(0, "\x00\x00\x00\x00", id3(0, "\x00\x00\x00\x00", frame)), ".mp3"},
		"id3 then hls":     {id3(0, "\x00\x00\x00\x00", playlist), ""},
		"bare frame":       {frame, ".mp3"},
		"reserved bitrate": {"\xff\xfb\xf0\x00", ""},
		"adts":             {"\xff\xf1\x50\x80", ".aac"},
		"utf-16 text":      {"\xff\xfe<\x00M\x00", ""},
		"zero padded mp3":  {"\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00" + frame, ".mp3"},
		"long zero pad":    {strings.Repeat("\x00", 4096) + frame, ".mp3"},
		"zeros then text":  {strings.Repeat("\x00", 16) + playlist, ""},
		"zeros only":       {strings.Repeat("\x00", 64), ""},
		"junk before mp3":  {"#EXTM3U\n" + frame, ""},
		"rf64":             {"RF64\xff\xff\xff\xffWAVEds64", ".wav"},
		"bw64":             {"BW64\xff\xff\xff\xffWAVEds64", ".wav"},
		"rf64 no ds64":     {"RF64\xff\xff\xff\xffWAVEfmt ", ""},
	} {
		assert.Equal(t, tc.want, mediaExt(tc.data), name)
	}
}
