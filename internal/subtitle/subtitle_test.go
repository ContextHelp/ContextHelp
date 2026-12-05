package subtitle

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func mustParse(t *testing.T, data string, f Format) Result {
	t.Helper()
	r, err := Parse([]byte(data), f)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return r
}

func checkCue(t *testing.T, c Cue, start, end int, speaker, text string) {
	t.Helper()
	if c.Start != ms(start) || c.End != ms(end) || c.Speaker != speaker || c.Text != text {
		t.Errorf("cue = {%v %v %q %q}, want {%v %v %q %q}", c.Start, c.End, c.Speaker, c.Text,
			ms(start), ms(end), speaker, text)
	}
}

func checkCount(t *testing.T, r Result, cues, skipped int) {
	t.Helper()
	if len(r.Cues) != cues || r.Skipped != skipped {
		t.Fatalf("cues=%d skipped=%d, want %d and %d: %+v", len(r.Cues), r.Skipped, cues, skipped, r.Cues)
	}
}

func TestWebVTTBasic(t *testing.T) {
	r, err := Parse(fixture(t, "webvtt.vtt"), VTT)
	if err != nil {
		t.Fatal(err)
	}
	checkCount(t, r, 3, 0)
	checkCue(t, r.Cues[0], 1000, 4000, "Dana Moss", "Welcome to the planning call.")
	checkCue(t, r.Cues[1], 4500, 7250, "Sam Rivera", "The budget & the timeline are on track.")
	checkCue(t, r.Cues[2], 3600000, 3602500, "", "Closing remarks follow. Second line of the closing.")
}

func TestWebVTTCRLFAndBOM(t *testing.T) {
	data := "\xef\xbb\xbf" + strings.ReplaceAll(string(fixture(t, "webvtt.vtt")), "\n", "\r\n")
	r := mustParse(t, data, VTT)
	checkCount(t, r, 3, 0)
	checkCue(t, r.Cues[0], 1000, 4000, "Dana Moss", "Welcome to the planning call.")
}

func TestWebVTTRequiresHeader(t *testing.T) {
	if _, err := Parse([]byte("00:00:01.000 --> 00:00:02.000\nhi\n"), VTT); !errors.Is(err, ErrNotWebVTT) {
		t.Fatalf("err = %v, want ErrNotWebVTT", err)
	}
	if _, err := Parse([]byte("WEBVTTX\n"), VTT); !errors.Is(err, ErrNotWebVTT) {
		t.Fatalf("WEBVTTX: err = %v, want ErrNotWebVTT", err)
	}
}

func TestWebVTTVoiceChangeSharesSpan(t *testing.T) {
	r := mustParse(t, "WEBVTT\n\n00:00:00.000 --> 00:00:10.000\n<v Ann>Hello there.</v>\n<v Bo>Hi back!!</v>\n", VTT)
	checkCount(t, r, 2, 0)
	if r.Cues[0].Speaker != "Ann" || r.Cues[1].Speaker != "Bo" {
		t.Fatalf("speakers: %+v", r.Cues)
	}
	if r.Cues[0].Start != 0 || r.Cues[0].End != r.Cues[1].Start || r.Cues[1].End != ms(10000) ||
		r.Cues[0].End <= r.Cues[0].Start {
		t.Fatalf("spans not shared out: %+v", r.Cues)
	}
}

func TestWebVTTVoiceChangeInTinySpanJoins(t *testing.T) {
	r := mustParse(t, "WEBVTT\n\n00:00:00.000 --> 00:00:00.001\n<v Ann>Hello there.</v><v Bo>Hi back.</v>\n", VTT)
	checkCount(t, r, 1, 0)
	if r.Cues[0].Speaker != "Ann" || r.Cues[0].Text != "Hello there. Bo: Hi back." {
		t.Fatalf("%+v", r.Cues[0])
	}
}

func TestMeetingNamePrefix(t *testing.T) {
	r, err := Parse(fixture(t, "meeting.vtt"), VTT)
	if err != nil {
		t.Fatal(err)
	}
	checkCount(t, r, 4, 0)
	if !r.Cues[0].SpeakerInferred {
		t.Error("prefix speaker not marked inferred")
	}
	checkCue(t, r.Cues[0], 5000, 9000, "Priya Nair", "Let's start with the roadmap review.")
	checkCue(t, r.Cues[1], 9500, 13000, "Tom Becker", "I have two items, the API freeze and the docs.")
}

func TestNamePrefixNeedsPattern(t *testing.T) {
	// One "Note:" cue is prose, not a speaker.
	r := mustParse(t, "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nNote: bring the slides.\n\n00:00:03.000 --> 00:00:04.000\nplain text\n", VTT)
	if r.Cues[0].Speaker != "" || r.Cues[0].Text != "Note: bring the slides." {
		t.Fatalf("%+v", r.Cues[0])
	}
	// A timestamp-like prefix is not a name.
	r = mustParse(t, "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n10:30 meeting starts\n\n00:00:03.000 --> 00:00:04.000\n11:30 lunch\n", VTT)
	if r.Cues[0].Speaker != "" {
		t.Fatalf("%+v", r.Cues[0])
	}
}

func TestSubRipBasic(t *testing.T) {
	r, err := Parse(fixture(t, "basic.srt"), SRT)
	if err != nil {
		t.Fatal(err)
	}
	checkCount(t, r, 3, 0)
	checkCue(t, r.Cues[0], 1000, 3500, "", "Hello and welcome.")
	checkCue(t, r.Cues[1], 4000, 7000, "", "This cue has two lines, one bold.")
	checkCue(t, r.Cues[2], 70250, 72000, "", "Top-placed caption.")
}

func TestSubRipCRLFAndBOM(t *testing.T) {
	data := "\xef\xbb\xbf" + strings.ReplaceAll(string(fixture(t, "basic.srt")), "\n", "\r\n")
	r := mustParse(t, data, SRT)
	checkCount(t, r, 3, 0)
	checkCue(t, r.Cues[1], 4000, 7000, "", "This cue has two lines, one bold.")
}

// rollingFixture is the automatic-caption file, with its one-space lines.
func rollingFixture(t *testing.T) []byte { return fixture(t, "rolling.vtt") }

// textLines counts the non-blank lines of cue payloads.
func textLines(s string) int {
	n := 0
	for _, b := range blocks(normalize([]byte(s)), true)[1:] {
		for _, l := range b[1:] {
			if strings.TrimSpace(l) != "" {
				n++
			}
		}
	}
	return n
}

func TestRollingAutoCaptionsCollapse(t *testing.T) {
	data := rollingFixture(t)
	r, err := Parse(data, VTT)
	if err != nil {
		t.Fatal(err)
	}
	checkCount(t, r, 4, 0)
	// 11 non-blank text lines across 8 cues collapse to 4 spoken lines.
	if got := textLines(string(data)); got != 11 {
		t.Fatalf("fixture has %d text lines, want 11", got)
	}
	checkCue(t, r.Cues[0], 1000, 3010, "", "the quarterly numbers are in and")
	checkCue(t, r.Cues[1], 3010, 5010, "", "we beat the plan")
	checkCue(t, r.Cues[2], 5010, 7010, "", "margins improved too")
	checkCue(t, r.Cues[3], 7010, 9010, "", "next quarter looks good")
}

func TestRepeatedLineWithoutWordTimesIsKept(t *testing.T) {
	// Outside automatic captions a repeated line is speech, not a re-show.
	r := mustParse(t, "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nNo.\n\n00:00:02.000 --> 00:00:03.000\nNo.\n", VTT)
	checkCount(t, r, 2, 0)
}

func TestMalformedSkipsAndCounts(t *testing.T) {
	cases := []struct {
		name, in      string
		f             Format
		cues, skipped int
	}{
		{"end before start", "WEBVTT\n\n00:00:05.000 --> 00:00:02.000\nbackwards\n\n00:00:06.000 --> 00:00:07.000\nok\n", VTT, 1, 1},
		{"zero length", "WEBVTT\n\n00:00:05.000 --> 00:00:05.000\nzero\n\n00:00:06.000 --> 00:00:07.000\nok\n", VTT, 1, 1},
		{"empty cue", "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<i> </i>\n\n00:00:06.000 --> 00:00:07.000\nok\n", VTT, 1, 1},
		{"bad timestamp", "WEBVTT\n\n00:00:01.000 --> 00:99:02.000\nbad\n\n00:00:06.000 --> 00:00:07.000\nok\n", VTT, 1, 1},
		{"block without timing", "WEBVTT\n\nstray text\n\n00:00:06.000 --> 00:00:07.000\nok\n", VTT, 1, 1},
		{"truncated after timing", "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nfine\n\n00:00:03.000 --> 00:00:04.000", VTT, 1, 1},
		{"truncated mid timing", "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nfine\n\n00:00:03.000 --> 00:0", VTT, 1, 1},
		{"truncated mid text", "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nfine\n\n00:00:03.000 --> 00:00:04.000\ncut of", VTT, 2, 0},
		{"header only", "WEBVTT\n", VTT, 0, 0},
		{"srt end before start", "1\n00:00:05,000 --> 00:00:02,000\nx\n\n2\n00:00:06,000 --> 00:00:07,000\nok\n", SRT, 1, 1},
		{"srt empty cue", "1\n00:00:01,000 --> 00:00:02,000\n\n2\n00:00:06,000 --> 00:00:07,000\nok\n", SRT, 1, 1},
		{"srt truncated counter", "1\n00:00:01,000 --> 00:00:02,000\nfine\n\n2", SRT, 1, 1},
		{"empty input", "", SRT, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mustParse(t, c.in, c.f)
			checkCount(t, r, c.cues, c.skipped)
			for _, cue := range r.Cues {
				if cue.End <= cue.Start || cue.Start < 0 || strings.TrimSpace(cue.Text) == "" {
					t.Errorf("unusable cue emitted: %+v", cue)
				}
			}
		})
	}
}

func TestOutOfOrderSortedOverlapKept(t *testing.T) {
	in := "WEBVTT\n\n00:00:10.000 --> 00:00:14.000\nlate\n\n00:00:01.000 --> 00:00:05.000\nearly\n\n00:00:03.000 --> 00:00:06.000\noverlaps early\n"
	r := mustParse(t, in, VTT)
	checkCount(t, r, 3, 0)
	if !r.Reordered {
		t.Error("Reordered not set")
	}
	checkCue(t, r.Cues[0], 1000, 5000, "", "early")
	checkCue(t, r.Cues[1], 3000, 6000, "", "overlaps early")
	checkCue(t, r.Cues[2], 10000, 14000, "", "late")
}

func TestInOrderNotMarkedReordered(t *testing.T) {
	if r, _ := Parse(fixture(t, "basic.srt"), SRT); r.Reordered {
		t.Error("Reordered set for ordered input")
	}
}

func TestUnknownFormat(t *testing.T) {
	if _, err := Parse(nil, "ass"); err == nil {
		t.Fatal("want error")
	}
}

func TestDetect(t *testing.T) {
	cases := []struct {
		name, ct, body string
		want           Format
		ok             bool
	}{
		{"a.VTT", "", "", VTT, true},
		{"a.srt", "", "", SRT, true},
		{"x", "text/vtt; charset=utf-8", "", VTT, true},
		{"x", "application/x-subrip", "", SRT, true},
		{"x", "", "\xef\xbb\xbfWEBVTT\n", VTT, true},
		{"x", "", "1\n00:00:01,000 --> 00:00:02,000\nhi\n", SRT, true},
		{"x.txt", "text/plain", "hello", "", false},
	}
	for _, c := range cases {
		got, ok := Detect(c.name, c.ct, []byte(c.body))
		if got != c.want || ok != c.ok {
			t.Errorf("Detect(%q,%q) = %q,%v want %q,%v", c.name, c.ct, got, ok, c.want, c.ok)
		}
	}
}

func TestNeverPanics(t *testing.T) {
	junk := []string{"-->", "WEBVTT\n\n-->\n-->", "\x00\xff\xfe", "1\n-->\n", "WEBVTT\n\n<v>\n00:00:01.000 --> 00:00:02.000\n<v ", "99999999999:00:00.000 --> 00:00:01.000\nx"}
	for _, j := range junk {
		for _, f := range []Format{VTT, SRT} {
			Parse([]byte(j), f) //nolint:errcheck // only asserting no panic
		}
	}
}

func TestVoiceTagSpeakerNotInferred(t *testing.T) {
	r, _ := Parse(fixture(t, "webvtt.vtt"), VTT)
	if r.Cues[0].Speaker == "" || r.Cues[0].SpeakerInferred {
		t.Fatalf("%+v", r.Cues[0])
	}
}

func prefixCues(lines ...string) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n")
	for i, l := range lines {
		fmt.Fprintf(&b, "\n00:00:%02d.000 --> 00:00:%02d.500\n%s\n", i*2, i*2, l)
	}
	return b.String()
}

func TestNamePrefixTightened(t *testing.T) {
	cases := map[string][]string{
		"sentence with colon":     {"The reason is simple: cost.", "The reason is simple: time.", "The reason is simple: risk."},
		"one repeated label":      {"Note: slide one.", "Note: slide two."},
		"names each used once":    {"Ann Lee: hi there.", "Bo Kim: hello."},
		"one name twice, one not": {"Ann Lee: hi there.", "Ann Lee: and again.", "Bo Kim: hello."},
		"punctuated name":         {"Dr. Who: one.", "Dr. Who: two.", "Mr. X: three.", "Mr. X: four."},
		"four words":              {"A B C D: one.", "A B C D: two.", "E F G H: three.", "E F G H: four."},
	}
	for name, lines := range cases {
		t.Run(name, func(t *testing.T) {
			for _, c := range mustParse(t, prefixCues(lines...), VTT).Cues {
				if c.Speaker != "" || c.SpeakerInferred {
					t.Errorf("speaker inferred from prose: %+v", c)
				}
			}
		})
	}
}

func TestNamePrefixOtherScripts(t *testing.T) {
	r := mustParse(t, prefixCues("Ольга: привет всем.", "Иван: добрый день.", "Ольга: начнем.", "Иван: да.", "李雷: 你好", "李雷: 再见"), VTT)
	want := []string{"Ольга", "Иван", "Ольга", "Иван", "李雷", "李雷"}
	for i, c := range r.Cues {
		if c.Speaker != want[i] || !c.SpeakerInferred {
			t.Errorf("cue %d = %+v, want speaker %q inferred", i, c, want[i])
		}
	}
}

func cueTexts(r Result) []string {
	var out []string
	for _, c := range r.Cues {
		out = append(out, c.Text)
	}
	return out
}

func TestWebVTTSplitsCuesAtTimingLine(t *testing.T) {
	for name, in := range map[string]string{
		"no blank line":  "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nA\n00:00:02.000 --> 00:00:03.000\nB",
		"one-space line": "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nA\n \n00:00:02.000 --> 00:00:03.000\nB",
	} {
		t.Run(name, func(t *testing.T) {
			r := mustParse(t, in, VTT)
			checkCount(t, r, 2, 0)
			checkCue(t, r.Cues[0], 1000, 2000, "", "A")
			checkCue(t, r.Cues[1], 2000, 3000, "", "B")
		})
	}
}

func TestRollingRepeatedLineTwoBackKept(t *testing.T) {
	r := mustParse(t, string(fixture(t, "rolling_repeat.vtt")), VTT)
	want := []string{"no way", "I said", "no way", "okay then"}
	if got := cueTexts(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("cues = %q, want %q", got, want)
	}
	checkCue(t, r.Cues[2], 3010, 4010, "", "no way")
}

func TestRollingThreeLineWindowNoDuplicates(t *testing.T) {
	r := mustParse(t, string(fixture(t, "rolling_three.vtt")), VTT)
	want := []string{"alpha one", "bravo two", "charlie three", "delta four", "echo five"}
	if got := cueTexts(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("cues = %q, want %q", got, want)
	}
	for _, c := range r.Cues {
		if c.End <= c.Start {
			t.Errorf("bad span %+v", c)
		}
	}
}

func TestRollingLineNotStretchedAcrossSilence(t *testing.T) {
	r := mustParse(t, string(fixture(t, "rolling_gap.vtt")), VTT)
	want := []string{"first line", "second line", "third line", "fourth line"}
	if got := cueTexts(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("cues = %q, want %q", got, want)
	}
	checkCue(t, r.Cues[1], 2010, 3010, "", "second line")
	checkCue(t, r.Cues[2], 20000, 21010, "", "third line")
}

func TestOneTimestampTagDoesNotMakeFileRolling(t *testing.T) {
	r := mustParse(t, string(fixture(t, "one_tag_chorus.vtt")), VTT)
	checkCount(t, r, 4, 0)
	checkCue(t, r.Cues[1], 3000, 5000, "Bo", "Hey hey hey")
	checkCue(t, r.Cues[2], 5000, 7000, "Bo", "Hey hey hey")
}

func TestOnlyDefinedTagsAreStripped(t *testing.T) {
	r := mustParse(t, "1\n00:00:01,000 --> 00:00:02,000\nif a < b and b > c then <i>x</i> <b>y</b> <font color=\"red\">z</font>\n", SRT)
	checkCue(t, r.Cues[0], 1000, 2000, "", "if a < b and b > c then x y z")
	r = mustParse(t, "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nx <c.red>y</c> <00:00:01.500>z <ruby>漢<rt>kan</rt></ruby> <lang en>hi</lang> a<b and b>c\n", VTT)
	checkCue(t, r.Cues[0], 1000, 2000, "", "x y z 漢kan hi a<b and b>c")
}

func TestSubRipBlankLineInsideCue(t *testing.T) {
	r := mustParse(t, "1\n00:00:01,000 --> 00:00:03,000\nfirst paragraph\n\nsecond paragraph\n\n2\n00:00:04,000 --> 00:00:05,000\nnext\n", SRT)
	checkCount(t, r, 2, 0)
	checkCue(t, r.Cues[0], 1000, 3000, "", "first paragraph second paragraph")
	checkCue(t, r.Cues[1], 4000, 5000, "", "next")
}

func TestMultiVoiceSplitMarksEstimatedSpan(t *testing.T) {
	r := mustParse(t, "WEBVTT\n\n00:00:00.000 --> 00:00:10.000\n<v Ann>Hello there.</v>\n<v Bo>Hi back!!</v>\n\n00:00:11.000 --> 00:00:12.000\n<v Ann>Alone.\n", VTT)
	checkCount(t, r, 3, 0)
	if !r.Cues[0].SpanEstimated || !r.Cues[1].SpanEstimated || r.Cues[2].SpanEstimated {
		t.Fatalf("SpanEstimated: %+v", r.Cues)
	}
}

func TestRollingReshowAfterSilenceDoesNotExtend(t *testing.T) {
	in := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nalpha<00:00:01.100> a\n\n00:00:02.000 --> 00:00:02.010\nalpha a\n\n" +
		"00:00:02.010 --> 00:00:03.000\nalpha a\nbeta<00:00:02.500> b\n\n00:00:03.000 --> 00:00:03.010\nbeta b\n\n" +
		"00:00:10.000 --> 00:00:10.010\nbeta b\n"
	r := mustParse(t, in, VTT)
	checkCount(t, r, 2, 0)
	checkCue(t, r.Cues[1], 2010, 3010, "", "beta b")
}
