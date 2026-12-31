// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package notifications

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeRichText_NormalOutputUnchanged(t *testing.T) {
	inputs := []string{
		`<p>Hi <b>team</b>,</p><p>See <a href="https://example.test/a?x=1&y=2">the doc</a> &amp; reply.</p><ul><li>one</li><li>two <i>x</i></li></ul><pre>a < b</pre>`,
		`<table><tr><th>Name</th><th>Value</th></tr><tr><td><p>cpu</p></td><td><div>13</div><p>ok</p></td></tr></table><p>after</p><blockquote>quoted <code>x</code></blockquote><span>tail`,
	}
	// Each entry is the plain output followed by the announcement output,
	// captured before the render limits were added.
	want := []string{
		"Hi <b>team</b>,<br>See <a href=\"https://example.test/a?x=1&amp;y=2\">the doc</a> &amp; reply.<br><ul><li>one</li><li>two <i>x</i></li></ul><pre style=\"margin:8px 0;padding:8px 16px;font-family:Consolas,Menlo,'Courier New',monospace;font-size:13px;line-height:1.5;background-color:#f4f4f5;border:1px solid #d4d4d8;border-radius:6px;white-space:pre-wrap;\">a &lt; b</pre>",
		"<p style=\"margin:0 0 12px;\">Hi <b>team</b>,</p><p style=\"margin:0 0 12px;\">See <a href=\"https://example.test/a?x=1&amp;y=2\">the doc</a> &amp; reply.</p><ul><li>one</li><li>two <i>x</i></li></ul><pre style=\"margin:8px 0;padding:8px 16px;font-family:Consolas,Menlo,'Courier New',monospace;font-size:13px;line-height:1.5;background-color:#f4f4f5;border:1px solid #d4d4d8;border-radius:6px;white-space:pre-wrap;\">a &lt; b</pre>",
		"<table cellspacing=\"0\" cellpadding=\"0\" style=\"border-collapse:collapse;margin:8px 0;\"><tr><th align=\"left\" valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;background-color:#f4f4f5;\">Name</th><th align=\"left\" valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;background-color:#f4f4f5;\">Value</th></tr><tr><td valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;\">cpu</td><td valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;\">13<br>ok</td></tr></table>after<br><blockquote style=\"margin:8px 0;padding:4px 12px;border-left:3px solid #d4d4d8;color:#52525b;\">quoted <code style=\"font-family:Consolas,Menlo,'Courier New',monospace;font-size:0.9em;background-color:#f4f4f5;padding:1px 4px;border-radius:3px;\">x</code></blockquote>tail",
		"<table cellspacing=\"0\" cellpadding=\"0\" style=\"border-collapse:collapse;margin:8px 0;\"><tr><th align=\"left\" valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;background-color:#f4f4f5;\">Name</th><th align=\"left\" valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;background-color:#f4f4f5;\">Value</th></tr><tr><td valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;\">cpu</td><td valign=\"top\" style=\"border:1px solid #d4d4d8;padding:6px 10px;\">13<br>ok</td></tr></table><p style=\"margin:0 0 12px;\">after</p><blockquote style=\"margin:8px 0;padding:4px 12px;border-left:3px solid #d4d4d8;color:#52525b;\">quoted <code style=\"font-family:Consolas,Menlo,'Courier New',monospace;font-size:0.9em;background-color:#f4f4f5;padding:1px 4px;border-radius:3px;\">x</code></blockquote>tail",
	}
	for i, in := range inputs {
		plain, _ := sanitizeRichText(in, &inlineImageBudget{})
		ann, _ := sanitizeAnnouncementRichText(in, &inlineImageBudget{})
		if plain != want[2*i] {
			t.Errorf("input %d plain output changed:\n got %q\nwant %q", i, plain, want[2*i])
		}
		if ann != want[2*i+1] {
			t.Errorf("input %d announcement output changed:\n got %q\nwant %q", i, ann, want[2*i+1])
		}
	}
}

// balanced reports whether every tag the output opens is closed, for the
// handful of tags these inputs produce.
func balanced(out string) bool {
	for _, tag := range []string{"p", "div", "td", "th", "tr", "table", "b"} {
		if strings.Count(out, "<"+tag+" ")+strings.Count(out, "<"+tag+">") != strings.Count(out, "</"+tag+">") {
			return false
		}
	}
	return true
}

func TestSanitizeRichText_LargeInputStaysBounded(t *testing.T) {
	cases := map[string]string{
		"unclosed p":     strings.Repeat("<p>", 200000) + "tail",
		"unclosed div":   strings.Repeat("<div>", 200000) + "tail",
		"nested td":      "<table><tr>" + strings.Repeat("<td>x", 100000) + "</tr></table>tail",
		"nested td+p":    strings.Repeat("<td><p>x", 100000) + "tail",
		"oversized text": strings.Repeat("a<b", 6<<20),
	}
	for name, in := range cases {
		for mode, fn := range map[string]func(string, *inlineImageBudget) (string, []InlineImage){
			"plain":        sanitizeRichText,
			"announcement": sanitizeAnnouncementRichText,
		} {
			out, _ := fn(in, &inlineImageBudget{})
			if len(out) > 8*maxRichTextInput {
				t.Errorf("%s/%s: output of %d bytes is not bounded", name, mode, len(out))
			}
			if !utf8.ValidString(out) {
				t.Errorf("%s/%s: output is not valid UTF-8", name, mode)
			}
			if !balanced(out) {
				t.Errorf("%s/%s: output has unclosed tags", name, mode)
			}
		}
	}
}

func TestSanitizeRichText_DroppedTagsKeepTheirText(t *testing.T) {
	in := strings.Repeat("<b>", maxOpenTagDepth+50) + "inner text" + strings.Repeat("</b>", maxOpenTagDepth+50)
	out, _ := sanitizeRichText(in, &inlineImageBudget{})
	if !strings.Contains(out, "inner text") {
		t.Fatalf("inner text lost: %q", out)
	}
	if got := strings.Count(out, "<b>"); got != maxOpenTagDepth {
		t.Errorf("kept %d open tags, want %d", got, maxOpenTagDepth)
	}
	if strings.Count(out, "<b>") != strings.Count(out, "</b>") {
		t.Errorf("open and close tags do not match")
	}
}

func TestTruncateRichTextInput(t *testing.T) {
	short := "<p>hello</p>"
	if got := truncateRichTextInput(short); got != short {
		t.Errorf("short input changed: %q", got)
	}
	// A multi-byte rune straddling the cut must not be split.
	long := strings.Repeat("a", maxRichTextInput-1) + "\u00e9tail"
	got := truncateRichTextInput(long)
	if len(got) > maxRichTextInput || !utf8.ValidString(got) {
		t.Errorf("bad cut: len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	// A cut that lands on a complete rune keeps it.
	long = strings.Repeat("a", maxRichTextInput-2) + "\u00e9tail"
	if got = truncateRichTextInput(long); !strings.HasSuffix(got, "\u00e9") {
		t.Errorf("complete rune dropped: %q", got[len(got)-4:])
	}
	long = strings.Repeat("a", maxRichTextInput) + "tail"
	if got = truncateRichTextInput(long); len(got) != maxRichTextInput {
		t.Errorf("ascii cut lost bytes: len=%d", len(got))
	}
	// A literal '<' is text, not a half-written tag: it and the text after it
	// stay.
	long = "1 < 2 " + strings.Repeat("x", maxRichTextInput)
	got = truncateRichTextInput(long)
	if !strings.HasPrefix(got, "1 < 2 x") || len(got) != maxRichTextInput {
		t.Errorf("literal '<' text lost: len=%d", len(got))
	}
	// A tag cut in half is dropped whole.
	long = strings.Repeat("a", maxRichTextInput-3) + "<a href=\"x\">more"
	got = truncateRichTextInput(long)
	if strings.Contains(got, "<") || len(got) > maxRichTextInput {
		t.Errorf("half tag kept: len=%d", len(got))
	}
}

func TestSanitizeRichText_TableCellDepth(t *testing.T) {
	// A paragraph inside a cell, however deeply nested or after mismatched
	// end tags, follows the plain in-cell rule (no block with a style).
	// Outside any cell the announcement rule applies.
	cases := []struct {
		name, in   string
		wantStyled bool
	}{
		{"outside table", "<p>x</p>", true},
		{"inside cell", "<table><tr><td><p>x</p></td></tr></table>", false},
		{"nested cells", "<table><tr><td><table><tr><td><p>x</p></td></tr></table><p>y</p></td></tr></table>", false},
		{"after table closed", "<table><tr><td>c</td></tr></table><p>x</p>", true},
		{"stray cell end tag", "</td><p>x</p>", true},
		{"mismatched end tags leave the cell open", "<table><tr><td></tr></table><p>x</p>", false},
		{"unclosed cell", "<table><tr><td>c<p>x</p>", false},
	}
	for _, c := range cases {
		out, _ := sanitizeAnnouncementRichText(c.in, &inlineImageBudget{})
		got := strings.Contains(out, `<p style="margin:0 0 12px;">`+"x")
		if got != c.wantStyled {
			t.Errorf("%s: styled paragraph = %v, want %v\n%s", c.name, got, c.wantStyled, out)
		}
	}
}

func TestSanitizeSubject(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"normal", "[Support] Case 123: Login fails", "[Support] Case 123: Login fails"},
		{"empty", "", ""},
		{"only whitespace and controls", " \r\n\t ", ""},
		{"crlf header attempt", "Hello\r\nBcc: someone@example.test", "Hello Bcc: someone@example.test"},
		{"embedded lf", "line one\nline two", "line one line two"},
		{"tab", "a\tb", "a b"},
		{"nul and del", "a\x00b\x7fc", "a b c"},
		{"unicode separators", "a\u2028b\u2029c\u0085d", "a b c d"},
		{"c1 controls", "a\u008db\u009cc", "a b c"},
		{"invalid utf-8 becomes U+FFFD", "a\xffb", "a\ufffdb"},
		{"trims", "\n  padded \r\n", "padded"},
		{"non-ascii text kept", "Caf\u00e9 \u65e5\u672c", "Caf\u00e9 \u65e5\u672c"},
	}
	for _, c := range cases {
		if got := sanitizeSubject(c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSendEmail_SubjectIsSingleLineOnTheWire(t *testing.T) {
	var got sendEmailRequest
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "ok"})
	}))
	defer apiSrv.Close()
	tokenSrv := newTokenServer(t)
	defer tokenSrv.Close()
	c := newTestClient(t, tokenSrv, apiSrv, "noreply@example.com")

	to := []string{"customer@example.com"}
	if err := c.SendEmail(context.Background(), to, nil, nil, nil, "Title\r\nBcc: x@example.test", "<p>hi</p>", nil); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if got.Subject != "Title Bcc: x@example.test" {
		t.Errorf("Subject = %q", got.Subject)
	}
	// A subject that is only control characters is rejected as empty.
	if err := c.SendEmail(context.Background(), to, nil, nil, nil, "\r\n", "<p>hi</p>", nil); err == nil {
		t.Error("want an error for a subject with no printable text")
	}
}

func TestSanitizeRichText_TruncationNoticeKeepsOutputBalanced(t *testing.T) {
	in := "<table><tr><td><b>" + strings.Repeat("x", maxRichTextInput)
	out, _ := sanitizeRichText(in, &inlineImageBudget{})
	if !strings.HasSuffix(out, truncatedNotice) {
		t.Fatalf("missing notice, output ends %q", out[len(out)-40:])
	}
	if !balanced(out) {
		t.Error("output has unclosed tags")
	}
	// The notice sits after every close, outside the open table.
	if i := strings.Index(out, "</table>"); i < 0 || i > strings.Index(out, truncatedNotice) {
		t.Error("notice is inside the table")
	}
	small, _ := sanitizeRichText("<p>short</p>", &inlineImageBudget{})
	if strings.Contains(small, "truncated") {
		t.Error("notice added to an input under the limit")
	}
}

func TestSanitizeRichText_DroppedTagsDoNotCloseWrittenOnes(t *testing.T) {
	in := strings.Repeat("<div>", maxOpenTagDepth-3) +
		"<table><tr><td><table><tr><td>inner</td></tr></table>" +
		"<p>tail</p></td></tr></table>" +
		strings.Repeat("</div>", maxOpenTagDepth-3)
	out, _ := sanitizeRichText(in, &inlineImageBudget{})
	tail, closeTable := strings.Index(out, "tail"), strings.Index(out, "</table>")
	if tail < 0 || closeTable < 0 || tail > closeTable {
		t.Errorf("tail left the outer table cell: tail=%d </table>=%d", tail, closeTable)
	}
	if strings.Count(out, "<table") != 1 || strings.Count(out, "</table>") != 1 {
		t.Errorf("want exactly one table, got %q", out[len(out)-200:])
	}
}

func TestSanitizeRichText_ManyUnknownTagsPastDepthCap(t *testing.T) {
	var in strings.Builder
	in.WriteString(strings.Repeat("<div>", maxOpenTagDepth-3))
	in.WriteString("<table><tr><td>")
	for i := 0; i < 20000; i++ {
		in.WriteString("<x" + strconv.Itoa(i) + ">")
	}
	in.WriteString("text<p>tail</p>")
	for i := 19999; i >= 0; i-- {
		in.WriteString("</x" + strconv.Itoa(i) + ">")
	}
	in.WriteString("</td></tr></table>" + strings.Repeat("</div>", maxOpenTagDepth-3))
	out, _ := sanitizeRichText(in.String(), &inlineImageBudget{})
	if !strings.Contains(out, "text") || !strings.Contains(out, "tail") {
		t.Fatalf("text lost")
	}
	if strings.Count(out, "<table") != 1 || strings.Count(out, "</table>") != 1 {
		t.Errorf("table structure changed")
	}
	if strings.Index(out, "tail") > strings.Index(out, "</table>") {
		t.Errorf("tail left the table")
	}
}
