package steps

import "testing"

// Emptied first children of a list item pull the next surviving child up
// onto the marker line, so the item neither stays empty nor loses its text.
func TestDistillREADME_ListItemPullUp(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"two emptied images", "- ![a](b)\n\n  ![c](d)\n\n  text\n", "- text\n"},
		{"two emptied img tags", "- <img src=a>\n\n  <img src=b>\n\n  text\n", "- text\n"},
		{"three emptied", "- ![a](b)\n\n  ![c](d)\n\n  ![e](f)\n\n  text\n", "- text\n"},
		{"ordered", "1. ![a](b)\n\n   ![c](d)\n\n   text\n", "1. text\n"},
		{"emptied then html text", "- ![a](b)\n\n  <img src=b>\n\n  <b>text</b>\n", "- text\n"},
		{"sibling kept", "- ![a](b)\n\n  ![c](d)\n\n  text\n- two\n", "- text\n- two\n"},
		{"in quote", "> - ![x](y)\n> - keep\n", "> - keep\n"},
		{"in quote, sole item", "> - ![x](y)\n\nafter\n", "after\n"},
		{"in quote with child", "> - ![x](y)\n>\n>   more\n", "> - more\n"},
		{"in quote, two emptied", "> - ![x](y)\n>\n>   ![z](w)\n>\n>   more\n", "> - more\n"},
		{"in quote, ordered", "> 1. ![x](y)\n> 2. keep\n", "> 2. keep\n"},
		{"nested quote", "> > - ![x](y)\n> > - keep\n", "> > - keep\n"},
		{"in quote, html child", "> - ![x](y)\n>\n>   <b>more</b>\n", "> - more\n"},
		{"thematic break not pulled up", "- ![x](y)\n\n  ---\n\n  text\n", "- text\n"},
		{"thematic break last", "- ![x](y)\n\n  ---\n\nafter\n", "after\n"},
		{"thematic break stars", "- ![x](y)\n\n  ***\n\n  text\n- two\n", "- text\n- two\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := distillREADME(tc.in, "")
			if got != tc.want {
				t.Errorf("in  %q\ngot  %q\nwant %q", tc.in, got, tc.want)
			}
			if again := distillREADME(got, ""); again != got {
				t.Errorf("not idempotent: %q -> %q", got, again)
			}
		})
	}
}

func TestDistillREADME_FollowupRules(t *testing.T) {
	tests := []struct{ name, in, want string }{
		// adjacent keys read as one chord
		{"kbd inline", "Press <kbd>Ctrl</kbd><kbd>J</kbd> now\n", "Press Ctrl+J now\n"},
		{"kbd inline symbol", "Press <kbd>⌘</kbd><kbd>J</kbd> (<kbd>Ctrl</kbd><kbd>J</kbd> on Linux)\n", "Press ⌘+J (Ctrl+J on Linux)\n"},
		{"kbd block", "<p>Press <kbd>Ctrl</kbd><kbd>J</kbd> now</p>\n", "Press Ctrl+J now\n"},
		{"kbd apart", "<kbd>a</kbd> <kbd>b</kbd>\n", "a b\n"},
		// HTML-derived text: no backslash inside code spans, entities stay literal
		{"code span from html", "<p>`Vec&lt;T&gt;` and Vec&lt;T&gt;</p>\n", "`Vec<T>` and Vec\\<T>\n"},
		{"entity text from html", "<p>&amp;lt;b&amp;gt; x</p>\n", "\\&lt;b\\&gt; x\n"},
		{"entity in code span from html", "<p>`&amp;lt;` y</p>\n", "`&lt;` y\n"},
		{"entity from markdown kept", "Fish &amp; chips\n", "Fish &amp; chips\n"},
		// tables
		{"table empty body row", "| A | B |\n|---|---|\n| ![x](y) | ![z](w) |\n| t | u |\n", "| A | B |\n|---|---|\n| t | u |\n"},
		{"table text header, empty body", "| Dark | Light |\n|---|---|\n| ![a](b) | ![c](d) |\n", "| Dark | Light |\n|---|---|\n"},
		{"table all empty", "intro\n\n| ![a](b) | ![c](d) |\n|---|---|\n| ![e](f) | ![g](h) |\n\nafter\n", "intro\n\nafter\n"},
		{"table in code", "```\n| | |\n|---|---|\n| | |\n```\n", "```\n| | |\n|---|---|\n| | |\n```\n"},
		{"table section emptied", "## A\n\ntext\n\n## Shots\n\n| ![a](b) | ![c](d) |\n|---|---|\n| ![e](f) | ![g](h) |\n", "## A\n\ntext\n"},
		// rules
		{"rules left by dropped sections", "Intro\n\n---\n\n## Sponsors\n\nthanks\n\n---\n\n## License\n\nMIT\n", "Intro\n"},
		{"rule at start", "---\n\ntext\n", "text\n"},
		{"rules collapse", "## A\n\ntext\n\n---\n\n---\n\n## B\n\nmore\n", "## A\n\ntext\n\n---\n\n## B\n\nmore\n"},
		{"rule before heading kept", "## A\n\ntext\n\n---\n\n## B\n\nmore\n", "## A\n\ntext\n\n---\n\n## B\n\nmore\n"},
		{"setext kept", "Title\n---\n\ntext\n", "Title\n---\n\ntext\n"},
		{"rule in code kept", "```\n---\n```\n", "```\n---\n```\n"},
		// table-of-contents items
		{"toc to dropped sections", "# T\n\n* [About](#about)\n* [Contributing](#contributing)\n  * [License](#license)\n\n## About\n\ntext, see [License](#license).\n\n## Contributing\n\nhelp\n\n## License\n\nMIT\n", "# T\n\n* [About](#about)\n\n## About\n\ntext, see [License](#license).\n"},
		{"toc to emptied section", "# T\n\n- [Gone](#gone)\n- [Here](#here)\n\n## Gone\n\n![a](b)\n\n## Here\n\ntext\n", "# T\n\n- [Here](#here)\n\n## Here\n\ntext\n"},
		{"toc item with more text kept", "# T\n\n- [License](#license) terms\n\n## License\n\nMIT\n", "# T\n\n- [License](#license) terms\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := distillREADME(tc.in, "")
			if got != tc.want {
				t.Errorf("in  %q\ngot  %q\nwant %q", tc.in, got, tc.want)
			}
			if again := distillREADME(got, ""); again != got {
				t.Errorf("not idempotent: %q -> %q", got, again)
			}
		})
	}
}

// Drops that depend on each other settle: what one pass leaves empty goes in
// the next, and the output distills to itself.
func TestDistillREADME_DropsSettle(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"rule left, title empty", "Title\n===\n\n---\n\n## License\n\nMIT\n", ""},
		{"contents emptied by dropped section", "# T\n\n## Contents\n\n- [Gallery](#gallery)\n\n## Gallery\n\n![a](b)\n\n## Usage\n\ntext\n", "# T\n\n## Usage\n\ntext\n"},
		{"rule after emptied item stays a rule", "Contents:\n- [License](#license)\n---\n\n## License\n\nMIT\n\n## Usage\n\ntext\n", "Contents:\n\n---\n\n## Usage\n\ntext\n"},
		{"lazy continuation keeps the item", "intro\n- [License](#license)\ncontinued lazy\n\n## License\n\nMIT\n", "intro\n- [License](#license)\ncontinued lazy\n"},
		{"item before heading goes", "## Contents\n\n- [License](#license)\n## Usage\n\ntext\n\n## License\n\nMIT\n", "## Usage\n\ntext\n"},
		{"nested setext underline at end kept", "- Title\n  ---\n", "- Title\n  ---\n"},
		{"emptied pulled child then break", "- ![a](b)\n\n  ![c](d)\n\n  ---\n", ""},
		{"emptied pulled child then break, text after", "- ![a](b)\n\n  ![c](d)\n\n  ---\n\nafter\n", "after\n"},
		{"emptied pulled child then break, quote", "> - ![a](b)\n>\n>   ![c](d)\n>\n>   ---\n\nafter\n", "after\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := distillREADME(tc.in, "")
			if got != tc.want {
				t.Errorf("in  %q\ngot  %q\nwant %q", tc.in, got, tc.want)
			}
			if again := distillREADME(got, ""); again != got {
				t.Errorf("not idempotent: %q -> %q", got, again)
			}
		})
	}
}
