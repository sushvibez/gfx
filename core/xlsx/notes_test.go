package xlsx

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

const (
	relThread = "http://schemas.microsoft.com/office/2017/10/relationships/"

	oldNotes = `<comments xmlns="x"><authors><author>Anna Berg</author><author>tc={AB-1}</author><author/></authors><commentList>
<comment ref="B2" authorId="0"><text><r><rPr><b/></rPr><t>Anna Berg:</t></r><r><t xml:space="preserve">
Ask for a_x000D_
price </t></r><rPh><t>said</t></rPh></text></comment>
<comment ref="C3" authorId="1"><text><t>[Threaded comment] not for you</t></text></comment>
<comment ref="D9" authorId="2"><text><t>nobody's: &lt;b&gt;</t></text></comment>
<comment ref="E1" authorId="0"><text/></comment>
<comment ref="F1" authorId="99"><text><t>who?</t></text></comment>
</commentList></comments>`

	threads = `<ThreadedComments xmlns="y">
<threadedComment ref="C3" dT="2027-01-02T10:30:00.50" personId="{p-2}" id="{ab-1}" done="1"><text>Is it the long one?</text></threadedComment>
<threadedComment ref="C3" dT="2027-01-04T08:00:00" personId="{P-2}" id="{AB-3}" parentId="{AB-1}"><text>Thanks,
done</text></threadedComment>
<threadedComment dT="2027-01-03T08:00:00" personId="{P-1}" id="{AB-2}" parentId="{AB-1}"><text>Yes, @Ben</text><mentions><mention mentionpersonId="{P-2}"/></mentions></threadedComment>
</ThreadedComments>`

	people = `<personList xmlns="y"><person displayName="Anna Berg" id="{P-1}"/><person displayName="Ben &amp; Co" id="{P-2}" userId="S::ben@example.org"/></personList>`
)

// noted is a book with both kinds of notes in its first sheet.
func noted(old, thread, who string) map[string]string {
	files := parts(`<sheetData><row r="2"><c r="B2"><v>1</v></c></row></sheetData>`, `<sheetData/>`)
	files["xl/worksheets/_rels/sheet1.xml.rels"] = `<Relationships><Relationship Id="a" Type="` + relType + `comments" Target="../comments1.xml"/>` +
		`<Relationship Id="b" Type="` + relThread + `threadedComment" Target="../threadedComments/threadedComment1.xml"/></Relationships>`
	files["xl/_rels/workbook.xml.rels"] = strings.Replace(files["xl/_rels/workbook.xml.rels"], `</Relationships>`,
		`<Relationship Id="p" Type="`+relThread+`person" Target="persons/person.xml"/></Relationships>`, 1)
	for name, s := range map[string]string{"xl/comments1.xml": old, "xl/threadedComments/threadedComment1.xml": thread, "xl/persons/person.xml": who} {
		if s != "" {
			files[name] = s
		}
	}
	return files
}

func (n *Note) String() string {
	if n == nil {
		return "none"
	}
	var out []string
	for _, r := range n.Remarks {
		at := ""
		if !r.At.IsZero() {
			at = r.At.Format(" 2006-01-02 15:04")
		}
		out = append(out, fmt.Sprintf("%s%s: %s", r.Author, at, r.Text))
	}
	s := strings.Join(out, " | ")
	if n.Done {
		s += " (done)"
	}
	return s
}

func TestNotes(t *testing.T) {
	_, s := readSheet(t, noted(oldNotes, threads, people), 0)
	for at, want := range map[Place]string{
		{1, 1}: "Anna Berg: Ask for a\nprice",
		{2, 2}: "Ben & Co 2027-01-02 10:30: Is it the long one? | Anna Berg 2027-01-03 08:00: Yes, @Ben | Ben & Co 2027-01-04 08:00: Thanks,\ndone (done)",
		{8, 3}: ": nobody's: <b>",
		{0, 4}: "none",
		{0, 5}: ": who?",
	} {
		if got := s.Notes[at].String(); got != want {
			t.Errorf("%s: %q, want %q", at.Name(), got, want)
		}
	}
	if len(s.Notes) != 4 || s.NotesLost {
		t.Errorf("%d notes, lost %v", len(s.Notes), s.NotesLost)
	}
	if _, s := readSheet(t, noted(oldNotes, threads, people), 1); len(s.Notes) != 0 || s.NotesLost {
		t.Errorf("another sheet has %v", s.Notes)
	}
}

// Whatever is wrong with the notes, the cells show.
func TestDamagedNotes(t *testing.T) {
	cut := func(s, at string) string { return s[:strings.Index(s, at)] }
	for name, c := range map[string]struct {
		files map[string]string
		n     int
		at    Place
		want  string
	}{
		"no parts":        {noted("", "", ""), 0, Place{}, "none"},
		"old cut off":     {noted(cut(oldNotes, `<comment ref="D9"`), threads, people), 2, Place{1, 1}, "Anna Berg: Ask for a\nprice"},
		"threads cut off": {noted(oldNotes, cut(threads, `<threadedComment dT`), people), 4, Place{2, 2}, "Ben & Co 2027-01-02 10:30: Is it the long one? | Ben & Co 2027-01-04 08:00: Thanks,\ndone (done)"},
		"no threads":      {noted(oldNotes, "<a", people), 4, Place{2, 2}, ": [Threaded comment] not for you"},
		"no place":        {noted(`<comments><comment ref="?"><text><t>a</t></text></comment><comment ref="ZZZ1"><text><t>a</t></text></comment></comments>`, threads, people), 1, Place{}, "none"},
	} {
		_, s := readSheet(t, c.files, 0)
		if s.String() != "B2=1" || len(s.Notes) != c.n || !s.NotesLost || s.Notes[c.at].String() != c.want {
			t.Errorf("%s: %q, %d notes, lost %v, %q", name, s, len(s.Notes), s.NotesLost, s.Notes[c.at])
		}
	}
	// Only the names are missing.
	_, s := readSheet(t, noted(oldNotes, threads, "<a"), 0)
	if got := s.Notes[Place{2, 2}].String(); !strings.HasPrefix(got, " 2027-01-02 10:30: Is") || s.NotesLost {
		t.Errorf("without persons: %q", got)
	}
}

func TestNoteLimits(t *testing.T) {
	a, b := maxRemarks, maxRemark
	defer func() { maxRemarks, maxRemark = a, b }()
	maxRemark = 7
	_, s := readSheet(t, noted(`<comments><comment ref="A1"><text><t>abcdeüöä</t><t>more</t></text></comment></comments>`, threads, people), 0)
	if got := s.Notes[Place{}].String(); got != ": abcdeü…" {
		t.Errorf("a long one: %q", got)
	}
	maxRemarks = 4
	_, s = readSheet(t, noted(oldNotes, threads, people), 0)
	if len(s.Notes) != 2 || !s.NotesLost || s.String() != "B2=1" {
		t.Errorf("%d notes, lost %v", len(s.Notes), s.NotesLost)
	}
}

func FuzzNotes(f *testing.F) {
	f.Add(oldNotes, threads, people)
	f.Fuzz(func(t *testing.T, old, thread, who string) {
		b, err := Open(context.Background(), pack(t, noted(old, thread, who)))
		if err != nil {
			t.Fatal(err)
		}
		s, err := b.Read(context.Background(), 0)
		if err != nil || s.String() != "B2=1" {
			t.Fatal(s, err)
		}
		for at, n := range s.Notes {
			if n == nil || len(n.Remarks) == 0 || at.Row < 0 || at.Col < 0 || at.Col >= MaxCols {
				t.Fatal(at, n)
			}
		}
	})
}
