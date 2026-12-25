package whiteboard

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func testBoard(raw string) *Document { return ParseBoard([]byte(raw)) }

func boardNode(t *testing.T, doc *Document, id string) Node {
	t.Helper()
	n, ok := doc.NodeByID(id)
	if !ok {
		t.Fatalf("node %q not found in %+v", id, doc.Nodes())
	}
	return n
}

func boardIDs(doc *Document) []string {
	nodes := doc.Nodes()
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.ID)
	}
	return out
}

func requireSharedErr(t *testing.T, err error, code string) *shared.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("want %s error, got nil", code)
	}
	se, ok := shared.AsError(err)
	if !ok {
		t.Fatalf("error %T (%v) is not *shared.Error", err, err)
	}
	if se.Code != code {
		t.Fatalf("error code = %s, want %s (%+v)", se.Code, code, se)
	}
	return se
}

func requireConflictNode(t *testing.T, err error, want Node) {
	t.Helper()
	requireSharedErr(t, err, shared.CodeConflict)
	actual, ok := ConflictActual(err)
	if !ok {
		t.Fatalf("conflict error has no actual node: %v", err)
	}
	if actual != want {
		t.Fatalf("conflict actual = %+v, want %+v", actual, want)
	}
}

func TestBoardParseSerializeRoundTrip(t *testing.T) {
	raw := `{"id":"n1a0","rev":1,"type":"markdown","text":"# 断网也能记账"}
{"id":"n3c8","rev":4,"type":"markdown","text":"## 断网时能做什么\n\n能新增、能修改；不能看报表。"}
{"id":"n7f2","rev":2,"type":"mermaid","text":"flowchart LR\n  A[记一笔] --> B[存本地]"}
{"id":"n9d1","rev":1,"type":"link","url":"/projects/记账本/issues/11"}
{"id":"n2b4","rev":1,"type":"image","url":"/files/chart.png"}
`
	doc := testBoard(raw)
	nodes := doc.Nodes()
	if len(nodes) != 5 || len(doc.BadLines()) != 0 {
		t.Fatalf("nodes=%d bad=%d, want 5/0", len(nodes), len(doc.BadLines()))
	}
	if nodes[0] != (Node{ID: "n1a0", Rev: 1, Type: TypeMarkdown, Text: "# 断网也能记账"}) {
		t.Fatalf("node0 = %+v", nodes[0])
	}
	if nodes[1].Rev != 4 || !strings.Contains(nodes[1].Text, "## 断网时能做什么\n\n") {
		t.Fatalf("node1 = %+v", nodes[1])
	}
	if nodes[2].Type != TypeMermaid || !strings.Contains(nodes[2].Text, "-->") || nodes[2].URL != "" {
		t.Fatalf("node2 = %+v", nodes[2])
	}
	if nodes[3].Type != TypeLink || nodes[3].URL != "/projects/记账本/issues/11" || nodes[3].Text != "" {
		t.Fatalf("node3 = %+v", nodes[3])
	}
	if nodes[4].Type != TypeImage || nodes[4].URL != "/files/chart.png" || nodes[4].Text != "" {
		t.Fatalf("node4 = %+v", nodes[4])
	}
	out := string(SerializeBoard(doc))
	if out != raw {
		t.Fatalf("round trip mismatch:\n%s\n---\n%s", out, raw)
	}
	if strings.Contains(out, `\u003e`) || !strings.Contains(out, "--> B[存本地]") {
		t.Fatalf("serialize escaped mermaid arrow: %s", out)
	}

	// Blank lines are ignored and do not appear after serialization.
	withBlanks := "\n  \n" + raw + "\n\n"
	again := ParseBoard([]byte(withBlanks))
	if got := string(SerializeBoard(again)); got != raw {
		t.Fatalf("blank-line parse/serialize mismatch:\n%s", got)
	}
	if empty := ParseBoard(nil); len(empty.Nodes()) != 0 || len(empty.BadLines()) != 0 || len(SerializeBoard(empty)) != 0 {
		t.Fatalf("empty document not empty: %+v / %q", empty, SerializeBoard(empty))
	}
}

func TestBoardParseBadLinesAndUnknownTypesPreserved(t *testing.T) {
	lines := []string{
		`{"id":"n1a0","rev":1,"type":"markdown","text":"first"}`,
		``,
		`  { "id": "n2b4", "rev": 1, "text": "missing type" }  `,
		`{not json`,
		`[1,2,3]`,
		`{"rev":1,"type":"markdown","text":"no id"}`,
		`{"id":"bad-id","rev":1,"type":"markdown","text":"bad id"}`,
		`{"id":"n3c8","rev":1,"type":"markdown"}`,
		`{"id":"n4d5","rev":1,"type":"link"}`,
		`{"id":"n5e6","rev":0,"type":"markdown","text":"zero rev"}`,
		`{"id":"n1a0","rev":2,"type":"markdown","text":"duplicate"}`,
		`{"id":"n6f7","rev":1,"type":"chart","text":"unknown type"}`,
		`{"id":"n7a8","rev":1,"type":"link","url":"/ok"}`,
		`{"id":"n8b9","rev":1,"type":"image","url":""}`,
	}
	raw := strings.Join(lines, "\n") + "\n"
	doc := testBoard(raw)
	if got := boardIDs(doc); len(got) != 2 || got[0] != "n1a0" || got[1] != "n7a8" {
		t.Fatalf("valid node ids = %v, want [n1a0 n7a8]", got)
	}
	bad := doc.BadLines()
	if len(bad) != 11 {
		t.Fatalf("bad lines = %d, want 11: %+v", len(bad), bad)
	}
	byLine := map[int]BadLine{}
	lastIndex := -1
	for _, b := range bad {
		if b.Line == 2 {
			t.Fatalf("blank line reported as bad: %+v", b)
		}
		if b.Index <= lastIndex {
			t.Fatalf("bad line indexes not increasing: %+v", bad)
		}
		lastIndex = b.Index
		if b.Raw == "" || b.Reason == "" {
			t.Fatalf("bad line missing raw/reason: %+v", b)
		}
		byLine[b.Line] = b
	}
	wantLines := []int{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 14}
	for _, ln := range wantLines {
		b, ok := byLine[ln]
		if !ok {
			t.Fatalf("no bad line for source line %d: %+v", ln, bad)
		}
		if b.Raw != lines[ln-1] {
			t.Fatalf("line %d raw = %q, want %q", ln, b.Raw, lines[ln-1])
		}
	}
	if b := byLine[3]; b.Kind != BadLineUnknownType {
		t.Fatalf("line3 kind = %q, want %q (%+v)", b.Kind, BadLineUnknownType, b)
	}
	if b := byLine[4]; b.Kind != BadLineInvalidJSON {
		t.Fatalf("line4 kind = %q, want invalid_json", b.Kind)
	}
	if b := byLine[5]; b.Kind != BadLineInvalidJSON {
		t.Fatalf("line5 kind = %q, want invalid_json", b.Kind)
	}
	if b := byLine[6]; b.Kind != BadLineMissingID {
		t.Fatalf("line6 kind = %q, want missing_id", b.Kind)
	}
	if b := byLine[7]; b.Kind != BadLineInvalidID {
		t.Fatalf("line7 kind = %q, want invalid_id", b.Kind)
	}
	if b := byLine[8]; b.Kind != BadLineMissingContent || !strings.Contains(b.Reason, "text") {
		t.Fatalf("line8 = %+v, want missing text", b)
	}
	if b := byLine[9]; b.Kind != BadLineMissingContent || !strings.Contains(b.Reason, "url") {
		t.Fatalf("line9 = %+v, want missing url", b)
	}
	if b := byLine[10]; b.Kind != BadLineInvalidRev {
		t.Fatalf("line10 kind = %q, want invalid_rev", b.Kind)
	}
	if b := byLine[11]; b.Kind != BadLineDuplicateID || b.NodeID != "n1a0" {
		t.Fatalf("line11 = %+v, want duplicate n1a0", b)
	}
	if b := byLine[12]; b.Kind != BadLineUnknownType || b.Type != "chart" || b.NodeID != "n6f7" {
		t.Fatalf("line12 = %+v, want unknown type chart", b)
	}
	if unknown := doc.UnknownTypes(); len(unknown) != 2 {
		t.Fatalf("unknown types = %+v, want 2", unknown)
	}

	// Serialize keeps every bad line byte-for-byte in its original relative slot.
	want := strings.Join(append(append([]string{}, lines[:1]...), lines[2:]...), "\n") + "\n"
	out := string(SerializeBoard(doc))
	if out != want {
		t.Fatalf("serialize mismatch:\nGOT:\n%s\nWANT:\n%s", out, want)
	}
	again := ParseBoard([]byte(out))
	if len(again.Nodes()) != 2 || len(again.BadLines()) != 11 {
		t.Fatalf("reparse nodes=%d bad=%d", len(again.Nodes()), len(again.BadLines()))
	}
	if string(SerializeBoard(again)) != out {
		t.Fatalf("second serialize not stable:\n%s", SerializeBoard(again))
	}
}

func TestBoardParsePreservesCRLFBadLineBytes(t *testing.T) {
	raw := "{\"id\":\"n1a0\",\"rev\":1,\"type\":\"markdown\",\"text\":\"ok\"}\r\n{bad line}\r\n{\"id\":\"n2b4\",\"rev\":1,\"type\":\"link\",\"url\":\"/x\"}\r\n"
	doc := ParseBoard([]byte(raw))
	if len(doc.Nodes()) != 2 || len(doc.BadLines()) != 1 {
		t.Fatalf("nodes=%d bad=%d", len(doc.Nodes()), len(doc.BadLines()))
	}
	if got := doc.BadLines()[0].Raw; got != "{bad line}\r" {
		t.Fatalf("bad raw = %q, want %q", got, "{bad line}\r")
	}
	want := "{\"id\":\"n1a0\",\"rev\":1,\"type\":\"markdown\",\"text\":\"ok\"}\n{bad line}\r\n{\"id\":\"n2b4\",\"rev\":1,\"type\":\"link\",\"url\":\"/x\"}\n"
	if got := string(SerializeBoard(doc)); got != want {
		t.Fatalf("serialize = %q, want %q", got, want)
	}
	if len(testBoard("").Nodes()) != 0 || len(testBoard("   \n\t\n").BadLines()) != 0 {
		t.Fatalf("blank document should be empty")
	}
}

func TestNewNodeIDAndCollisionAvoidance(t *testing.T) {
	idRe := regexp.MustCompile(`^n[0-9a-f]{4}$`)
	for i := 0; i < 200; i++ {
		if id := NewNodeID(); !idRe.MatchString(id) {
			t.Fatalf("NewNodeID = %q, want n + 4 lowercase hex", id)
		}
	}
	taken := map[string]bool{}
	for i := 0; i < 0x10000-1; i++ {
		taken[fmt.Sprintf("n%04x", i)] = true
	}
	if got := NewUniqueNodeID(taken); got != "nffff" {
		t.Fatalf("NewUniqueNodeID with only nffff free = %q", got)
	}
	taken["nffff"] = true
	if got := NewUniqueNodeID(taken); got != "" {
		t.Fatalf("NewUniqueNodeID with full space = %q, want empty", got)
	}

	doc := testBoard(`{"id":"n0001","rev":1,"type":"markdown","text":"a"}` + "\n")
	calls := 0
	gen := func() string {
		calls++
		switch calls {
		case 1, 2:
			return "n0001" // already used
		case 3:
			return "n0002" // first new id
		case 4:
			return "BAD" // invalid format
		case 5:
			return "n0002" // now used in the same batch
		default:
			return "n0003"
		}
	}
	out, err := ApplyOpsWithIDGen(doc, []Op{
		{Op: "insert", Type: TypeMarkdown, Text: "b"},
		{Op: "insert", Type: TypeMarkdown, Text: "c"},
	}, gen)
	if err != nil {
		t.Fatalf("insert with collisions: %v", err)
	}
	if got := boardIDs(out); len(got) != 3 || got[0] != "n0001" || got[1] != "n0002" || got[2] != "n0003" {
		t.Fatalf("ids = %v, want [n0001 n0002 n0003]", got)
	}
	if calls != 6 {
		t.Fatalf("id generator calls = %d, want 6", calls)
	}
	if len(doc.Nodes()) != 1 || doc.Nodes()[0].ID != "n0001" {
		t.Fatalf("input document mutated: %+v", doc.Nodes())
	}

	// A generator that can never produce a usable id fails without mutating the doc.
	badOut, err := ApplyOpsWithIDGen(doc, []Op{{Op: "insert", Type: TypeMarkdown, Text: "x"}}, func() string { return "nope" })
	if err == nil || badOut != nil {
		t.Fatalf("unusable generator: out=%v err=%v, want error", badOut, err)
	}
	if len(doc.Nodes()) != 1 {
		t.Fatalf("input mutated after id failure")
	}
}

func TestApplyOpsUpdate(t *testing.T) {
	raw := `{"id":"n1a0","rev":1,"type":"markdown","text":"old"}
{"id":"n2b4","rev":3,"type":"markdown","text":"other"}
{"id":"n3c8","rev":2,"type":"link","url":"/old"}
`
	doc := testBoard(raw)

	out, err := ApplyOps(doc, []Op{
		{Op: "update", ID: "n1a0", Rev: 1, Text: "new"},
		{Op: "update", ID: "n2b4", Rev: 3, Type: TypeLink, URL: "/conv"},
		{Op: "update", ID: "n1a0", Rev: 2, Type: TypeMermaid},
		{Op: "update", ID: "n3c8", Rev: 2, Type: TypeMarkdown, Text: "from link"},
	})
	if err != nil {
		t.Fatalf("update ops: %v", err)
	}
	if got := boardNode(t, out, "n1a0"); got != (Node{ID: "n1a0", Rev: 3, Type: TypeMermaid, Text: "new"}) {
		t.Fatalf("n1a0 = %+v", got)
	}
	if got := boardNode(t, out, "n2b4"); got != (Node{ID: "n2b4", Rev: 4, Type: TypeLink, URL: "/conv"}) {
		t.Fatalf("n2b4 = %+v", got)
	}
	if got := boardNode(t, out, "n3c8"); got != (Node{ID: "n3c8", Rev: 3, Type: TypeMarkdown, Text: "from link"}) {
		t.Fatalf("n3c8 = %+v", got)
	}
	if got := string(SerializeBoard(doc)); got != raw {
		t.Fatalf("input document mutated:\n%s", got)
	}

	// Changing type clears the field that is not applicable.
	cleared, err := ApplyOps(doc, []Op{{Op: "update", ID: "n3c8", Rev: 2, Type: TypeImage, URL: "/img", Text: "ignored"}})
	if err != nil {
		t.Fatalf("update with inapplicable field: %v", err)
	}
	if got := boardNode(t, cleared, "n3c8"); got != (Node{ID: "n3c8", Rev: 3, Type: TypeImage, URL: "/img"}) {
		t.Fatalf("n3c8 cleared = %+v", got)
	}

	// Omitted content keeps the current field of the same field family.
	kept, err := ApplyOps(doc, []Op{{Op: "update", ID: "n1a0", Rev: 1, Type: TypeMermaid}})
	if err != nil {
		t.Fatalf("type-only update: %v", err)
	}
	if got := boardNode(t, kept, "n1a0"); got != (Node{ID: "n1a0", Rev: 2, Type: TypeMermaid, Text: "old"}) {
		t.Fatalf("n1a0 type-only = %+v", got)
	}

	// Conflict carries the full actual node (link/url variant).
	_, err = ApplyOps(doc, []Op{{Op: "update", ID: "n3c8", Rev: 1, URL: "/new"}})
	requireConflictNode(t, err, Node{ID: "n3c8", Rev: 2, Type: TypeLink, URL: "/old"})

	// Conflict carries the full actual node (markdown/text variant).
	_, err = ApplyOps(doc, []Op{{Op: "update", ID: "n1a0", Rev: 5, Text: "x"}})
	requireConflictNode(t, err, Node{ID: "n1a0", Rev: 1, Type: TypeMarkdown, Text: "old"})

	cases := []struct {
		name string
		op   Op
		code string
	}{
		{"missing id", Op{Op: "update", Rev: 1, Text: "x"}, shared.CodeBadArg},
		{"invalid id", Op{Op: "update", ID: "nope", Rev: 1, Text: "x"}, shared.CodeBadArg},
		{"missing rev", Op{Op: "update", ID: "n1a0", Text: "x"}, shared.CodeBadArg},
		{"negative rev", Op{Op: "update", ID: "n1a0", Rev: -1, Text: "x"}, shared.CodeBadArg},
		{"not found", Op{Op: "update", ID: "n9999", Rev: 1, Text: "x"}, shared.CodeNotFound},
		{"unknown type", Op{Op: "update", ID: "n1a0", Rev: 1, Type: "chart", Text: "x"}, shared.CodeBadArg},
		{"link to markdown without text", Op{Op: "update", ID: "n3c8", Rev: 2, Type: TypeMarkdown}, shared.CodeBadArg},
		{"markdown to image without url", Op{Op: "update", ID: "n1a0", Rev: 1, Type: TypeImage}, shared.CodeBadArg},
		{"blank text", Op{Op: "update", ID: "n1a0", Rev: 1, Text: "   "}, shared.CodeBadArg},
		{"blank url", Op{Op: "update", ID: "n3c8", Rev: 2, Type: TypeLink, URL: "  "}, shared.CodeBadArg},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fresh := testBoard(raw)
			out, err := ApplyOps(fresh, []Op{tc.op})
			requireSharedErr(t, err, tc.code)
			if out != nil {
				t.Fatalf("failed batch returned doc: %+v", out)
			}
			if got := string(SerializeBoard(fresh)); got != raw {
				t.Fatalf("input mutated on error:\n%s", got)
			}
		})
	}
}

func TestApplyOpsInsertOrderingAndValidation(t *testing.T) {
	raw := `{"id":"n1a0","rev":1,"type":"markdown","text":"A"}
{"id":"n2b4","rev":1,"type":"markdown","text":"B"}
{"id":"n3c8","rev":1,"type":"markdown","text":"C"}
`
	markers := func(doc *Document, newID string) []string {
		nodes := doc.Nodes()
		out := make([]string, 0, len(nodes))
		for _, n := range nodes {
			if n.ID == newID {
				out = append(out, "NEW")
			} else {
				out = append(out, n.ID)
			}
		}
		return out
	}
	cases := []struct {
		name string
		op   Op
		want []string
	}{
		{"append omitted", Op{Op: "insert", Type: TypeMarkdown, Text: "N"}, []string{"n1a0", "n2b4", "n3c8", "NEW"}},
		{"append empty", Op{Op: "insert", After: "", Type: TypeMarkdown, Text: "N"}, []string{"n1a0", "n2b4", "n3c8", "NEW"}},
		{"after middle", Op{Op: "insert", After: "n1a0", Type: TypeMarkdown, Text: "N"}, []string{"n1a0", "NEW", "n2b4", "n3c8"}},
		{"before middle", Op{Op: "insert", Before: "n2b4", Type: TypeMarkdown, Text: "N"}, []string{"n1a0", "NEW", "n2b4", "n3c8"}},
		{"before first", Op{Op: "insert", Before: "n1a0", Type: TypeMarkdown, Text: "N"}, []string{"NEW", "n1a0", "n2b4", "n3c8"}},
		{"after last", Op{Op: "insert", After: "n3c8", Type: TypeMarkdown, Text: "N"}, []string{"n1a0", "n2b4", "n3c8", "NEW"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := testBoard(raw)
			out, err := ApplyOps(doc, []Op{tc.op})
			if err != nil {
				t.Fatalf("insert: %v", err)
			}
			nodes := out.Nodes()
			if len(nodes) != 4 {
				t.Fatalf("nodes = %d, want 4: %+v", len(nodes), nodes)
			}
			var inserted *Node
			for i := range nodes {
				if nodes[i].Text == "N" {
					inserted = &nodes[i]
				}
			}
			if inserted == nil {
				t.Fatalf("inserted node missing: %+v", nodes)
			}
			if !ValidNodeID(inserted.ID) || inserted.Rev != 1 || inserted.Type != TypeMarkdown || inserted.Text != "N" {
				t.Fatalf("inserted = %+v", inserted)
			}
			if got := markers(out, inserted.ID); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
			if got := string(SerializeBoard(doc)); got != raw {
				t.Fatalf("input mutated:\n%s", got)
			}
		})
	}

	// Non-text node content and clearing of the inapplicable field.
	doc := testBoard(raw)
	out, err := ApplyOps(doc, []Op{
		{Op: "insert", Type: TypeLink, URL: "/u", Text: "ignored", After: "n1a0"},
		{Op: "insert", Type: TypeImage, URL: "/i"},
		{Op: "insert", Type: TypeMermaid, Text: "graph TD", URL: "/ignored"},
	})
	if err != nil {
		t.Fatalf("insert typed nodes: %v", err)
	}
	var link, image, mermaid Node
	for _, n := range out.Nodes() {
		switch n.Type {
		case TypeLink:
			link = n
		case TypeImage:
			image = n
		case TypeMermaid:
			mermaid = n
		}
	}
	if link.URL != "/u" || link.Text != "" || link.Rev != 1 || !ValidNodeID(link.ID) {
		t.Fatalf("link = %+v", link)
	}
	if image.URL != "/i" || image.Text != "" || image.Rev != 1 {
		t.Fatalf("image = %+v", image)
	}
	if mermaid.Text != "graph TD" || mermaid.URL != "" || mermaid.Rev != 1 {
		t.Fatalf("mermaid = %+v", mermaid)
	}

	errCases := []struct {
		name string
		op   Op
		code string
	}{
		{"after missing", Op{Op: "insert", After: "n0000", Type: TypeMarkdown, Text: "N"}, shared.CodeNotFound},
		{"before missing", Op{Op: "insert", Before: "n0000", Type: TypeMarkdown, Text: "N"}, shared.CodeNotFound},
		{"after invalid", Op{Op: "insert", After: "bad", Type: TypeMarkdown, Text: "N"}, shared.CodeBadArg},
		{"before invalid", Op{Op: "insert", Before: "bad", Type: TypeMarkdown, Text: "N"}, shared.CodeBadArg},
		{"after and before", Op{Op: "insert", After: "n1a0", Before: "n2b4", Type: TypeMarkdown, Text: "N"}, shared.CodeBadArg},
		{"missing type", Op{Op: "insert", Text: "N"}, shared.CodeBadArg},
		{"unknown type", Op{Op: "insert", Type: "chart", Text: "N"}, shared.CodeBadArg},
		{"markdown without text", Op{Op: "insert", Type: TypeMarkdown}, shared.CodeBadArg},
		{"markdown blank text", Op{Op: "insert", Type: TypeMermaid, Text: "  "}, shared.CodeBadArg},
		{"link without url", Op{Op: "insert", Type: TypeLink}, shared.CodeBadArg},
		{"image blank url", Op{Op: "insert", Type: TypeImage, URL: " "}, shared.CodeBadArg},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			fresh := testBoard(raw)
			out, err := ApplyOps(fresh, []Op{tc.op})
			requireSharedErr(t, err, tc.code)
			if out != nil {
				t.Fatalf("failed insert returned doc: %+v", out)
			}
			if got := string(SerializeBoard(fresh)); got != raw {
				t.Fatalf("input mutated on error:\n%s", got)
			}
		})
	}
}

func TestApplyOpsInsertAndMoveWithBadLines(t *testing.T) {
	raw := `bad0
{"id":"n1a0","rev":1,"type":"markdown","text":"A"}
bad1
{"id":"n2b4","rev":1,"type":"markdown","text":"B"}
bad2
bad3
{"id":"n3c8","rev":1,"type":"markdown","text":"C"}
bad4
`
	entryMarkers := func(doc *Document, newID string) []string {
		out := make([]string, 0, len(doc.Entries))
		for _, e := range doc.Entries {
			if e.BadLine != nil {
				out = append(out, e.BadLine.Raw)
			} else if e.Node != nil {
				if e.Node.ID == newID {
					out = append(out, "NEW")
				} else {
					out = append(out, e.Node.ID)
				}
			}
		}
		return out
	}
	wantMarkers := func(got []string, want ...string) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("entry order = %v, want %v", got, want)
		}
	}
	checkBadLines := func(t *testing.T, doc *Document) {
		t.Helper()
		wantRaws := []string{"bad0", "bad1", "bad2", "bad3", "bad4"}
		bad := doc.BadLines()
		if len(bad) != len(wantRaws) {
			t.Fatalf("bad lines = %+v", bad)
		}
		for i, b := range bad {
			if b.Raw != wantRaws[i] || b.Line != []int{1, 3, 5, 6, 8}[i] {
				t.Fatalf("bad[%d] = %+v", i, b)
			}
			if b.Index <= 0 && i > 0 {
				t.Fatalf("bad[%d] index = %d", i, b.Index)
			}
		}
	}

	// insert after first node: lands at the end of the A..B gap, after bad1.
	doc := testBoard(raw)
	out, err := ApplyOps(doc, []Op{{Op: "insert", After: "n1a0", Type: TypeMarkdown, Text: "N"}})
	if err != nil {
		t.Fatalf("insert after with bad lines: %v", err)
	}
	newID := ""
	for _, n := range out.Nodes() {
		if n.Text == "N" {
			newID = n.ID
		}
	}
	wantMarkers(entryMarkers(out, newID), "bad0", "n1a0", "bad1", "NEW", "n2b4", "bad2", "bad3", "n3c8", "bad4")
	checkBadLines(t, out)
	for _, b := range out.BadLines() {
		if out.Entries[b.Index].BadLine == nil || out.Entries[b.Index].BadLine.Raw != b.Raw {
			t.Fatalf("bad line index %d does not point to itself: %+v", b.Index, out.Entries)
		}
	}

	// insert before B is equivalent to insert after A.
	doc = testBoard(raw)
	out, err = ApplyOps(doc, []Op{{Op: "insert", Before: "n2b4", Type: TypeMarkdown, Text: "N"}})
	if err != nil {
		t.Fatalf("insert before with bad lines: %v", err)
	}
	newID = ""
	for _, n := range out.Nodes() {
		if n.Text == "N" {
			newID = n.ID
		}
	}
	wantMarkers(entryMarkers(out, newID), "bad0", "n1a0", "bad1", "NEW", "n2b4", "bad2", "bad3", "n3c8", "bad4")

	// insert before the first node leaves leading bad lines at the top.
	doc = testBoard(raw)
	out, err = ApplyOps(doc, []Op{{Op: "insert", Before: "n1a0", Type: TypeMarkdown, Text: "N"}})
	if err != nil {
		t.Fatalf("insert before first with bad lines: %v", err)
	}
	newID = ""
	for _, n := range out.Nodes() {
		if n.Text == "N" {
			newID = n.ID
		}
	}
	wantMarkers(entryMarkers(out, newID), "bad0", "NEW", "n1a0", "bad1", "n2b4", "bad2", "bad3", "n3c8", "bad4")

	// append (after omitted) is after trailing bad lines.
	doc = testBoard(raw)
	out, err = ApplyOps(doc, []Op{{Op: "insert", Type: TypeMarkdown, Text: "N"}})
	if err != nil {
		t.Fatalf("append with bad lines: %v", err)
	}
	newID = ""
	for _, n := range out.Nodes() {
		if n.Text == "N" {
			newID = n.ID
		}
	}
	wantMarkers(entryMarkers(out, newID), "bad0", "n1a0", "bad1", "n2b4", "bad2", "bad3", "n3c8", "bad4", "NEW")

	// Move C after A: C lands at the end of the A..B gap (after bad1).
	doc = testBoard(raw)
	moved, err := ApplyOps(doc, []Op{{Op: "move", ID: "n3c8", After: "n1a0"}})
	if err != nil {
		t.Fatalf("move after with bad lines: %v", err)
	}
	wantMarkers(entryMarkers(moved, ""), "bad0", "n1a0", "bad1", "n3c8", "n2b4", "bad2", "bad3", "bad4")
	checkBadLines(t, moved)
	if n := boardNode(t, moved, "n3c8"); n.Rev != 1 || n.Text != "C" {
		t.Fatalf("moved node changed: %+v", n)
	}

	// Move B before A: B is inserted directly before A, leaving bad0 first.
	doc = testBoard(raw)
	moved, err = ApplyOps(doc, []Op{{Op: "move", ID: "n2b4", Before: "n1a0"}})
	if err != nil {
		t.Fatalf("move before with bad lines: %v", err)
	}
	wantMarkers(entryMarkers(moved, ""), "bad0", "n2b4", "n1a0", "bad1", "bad2", "bad3", "n3c8", "bad4")

	// Move to end (after omitted) is after trailing bad lines.
	doc = testBoard(raw)
	moved, err = ApplyOps(doc, []Op{{Op: "move", ID: "n1a0"}})
	if err != nil {
		t.Fatalf("move to end with bad lines: %v", err)
	}
	wantMarkers(entryMarkers(moved, ""), "bad0", "bad1", "n2b4", "bad2", "bad3", "n3c8", "bad4", "n1a0")

	// Move B after C skips C's trailing bad3 and lands at the end.
	doc = testBoard(raw)
	moved, err = ApplyOps(doc, []Op{{Op: "move", ID: "n2b4", After: "n3c8"}})
	if err != nil {
		t.Fatalf("move after C with bad lines: %v", err)
	}
	wantMarkers(entryMarkers(moved, ""), "bad0", "n1a0", "bad1", "bad2", "bad3", "n3c8", "bad4", "n2b4")
}

func TestApplyOpsMoveAndDeleteValidation(t *testing.T) {
	raw := `{"id":"n1a0","rev":1,"type":"markdown","text":"A"}
{"id":"n2b4","rev":1,"type":"markdown","text":"B"}
{"id":"n3c8","rev":1,"type":"markdown","text":"C"}
{"id":"n4d5","rev":1,"type":"markdown","text":"D"}
`
	moveCases := []struct {
		name string
		op   Op
		want []string
	}{
		{"move after", Op{Op: "move", ID: "n3c8", After: "n1a0"}, []string{"n1a0", "n3c8", "n2b4", "n4d5"}},
		{"move before", Op{Op: "move", ID: "n1a0", Before: "n3c8"}, []string{"n2b4", "n1a0", "n3c8", "n4d5"}},
		{"move after adjacent", Op{Op: "move", ID: "n1a0", After: "n2b4"}, []string{"n2b4", "n1a0", "n3c8", "n4d5"}},
		{"move before adjacent", Op{Op: "move", ID: "n2b4", Before: "n1a0"}, []string{"n2b4", "n1a0", "n3c8", "n4d5"}},
		{"move before first", Op{Op: "move", ID: "n3c8", Before: "n1a0"}, []string{"n3c8", "n1a0", "n2b4", "n4d5"}},
		{"move to end", Op{Op: "move", ID: "n1a0"}, []string{"n2b4", "n3c8", "n4d5", "n1a0"}},
		{"move last to end no-op", Op{Op: "move", ID: "n4d5"}, []string{"n1a0", "n2b4", "n3c8", "n4d5"}},
	}
	for _, tc := range moveCases {
		t.Run(tc.name, func(t *testing.T) {
			doc := testBoard(raw)
			out, err := ApplyOps(doc, []Op{tc.op})
			if err != nil {
				t.Fatalf("move: %v", err)
			}
			if got := boardIDs(out); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
			for _, n := range out.Nodes() {
				if n.Rev != 1 {
					t.Fatalf("move changed rev: %+v", n)
				}
			}
			if got := string(SerializeBoard(doc)); got != raw {
				t.Fatalf("input mutated:\n%s", got)
			}
		})
	}

	badOps := []struct {
		name string
		op   Op
		code string
	}{
		{"move missing id", Op{Op: "move", After: "n1a0"}, shared.CodeBadArg},
		{"move invalid id", Op{Op: "move", ID: "bad", After: "n1a0"}, shared.CodeBadArg},
		{"move missing node", Op{Op: "move", ID: "n9999", After: "n1a0"}, shared.CodeNotFound},
		{"move after missing", Op{Op: "move", ID: "n1a0", After: "n0000"}, shared.CodeNotFound},
		{"move before missing", Op{Op: "move", ID: "n1a0", Before: "n0000"}, shared.CodeNotFound},
		{"move after invalid", Op{Op: "move", ID: "n1a0", After: "bad"}, shared.CodeBadArg},
		{"move before invalid", Op{Op: "move", ID: "n1a0", Before: "bad"}, shared.CodeBadArg},
		{"move after self", Op{Op: "move", ID: "n2b4", After: "n2b4"}, shared.CodeBadArg},
		{"move before self", Op{Op: "move", ID: "n2b4", Before: "n2b4"}, shared.CodeBadArg},
		{"move after and before", Op{Op: "move", ID: "n2b4", After: "n1a0", Before: "n3c8"}, shared.CodeBadArg},
		{"delete missing id", Op{Op: "delete", Rev: 1}, shared.CodeBadArg},
		{"delete invalid id", Op{Op: "delete", ID: "bad", Rev: 1}, shared.CodeBadArg},
		{"delete missing rev", Op{Op: "delete", ID: "n1a0"}, shared.CodeBadArg},
		{"delete negative rev", Op{Op: "delete", ID: "n1a0", Rev: -2}, shared.CodeBadArg},
		{"delete missing node", Op{Op: "delete", ID: "n9999", Rev: 1}, shared.CodeNotFound},
		{"delete conflict", Op{Op: "delete", ID: "n2b4", Rev: 2}, shared.CodeConflict},
	}
	for _, tc := range badOps {
		t.Run(tc.name, func(t *testing.T) {
			doc := testBoard(raw)
			out, err := ApplyOps(doc, []Op{tc.op})
			requireSharedErr(t, err, tc.code)
			if tc.code == shared.CodeConflict {
				requireConflictNode(t, err, Node{ID: "n2b4", Rev: 1, Type: TypeMarkdown, Text: "B"})
			}
			if out != nil {
				t.Fatalf("failed op returned doc: %+v", out)
			}
			if got := string(SerializeBoard(doc)); got != raw {
				t.Fatalf("input mutated on error:\n%s", got)
			}
		})
	}

	// Delete removes only the node; bad lines stay put.
	withBad := `bad0
{"id":"n1a0","rev":1,"type":"markdown","text":"A"}
bad1
{"id":"n2b4","rev":1,"type":"markdown","text":"B"}
bad2
{"id":"n3c8","rev":1,"type":"markdown","text":"C"}
bad3
`
	doc := testBoard(withBad)
	out, err := ApplyOps(doc, []Op{{Op: "delete", ID: "n2b4", Rev: 1}})
	if err != nil {
		t.Fatalf("delete with bad lines: %v", err)
	}
	var markers []string
	for _, e := range out.Entries {
		if e.BadLine != nil {
			markers = append(markers, e.BadLine.Raw)
		} else if e.Node != nil {
			markers = append(markers, e.Node.ID)
		}
	}
	want := []string{"bad0", "n1a0", "bad1", "bad2", "n3c8", "bad3"}
	if fmt.Sprint(markers) != fmt.Sprint(want) {
		t.Fatalf("entries after delete = %v, want %v", markers, want)
	}
	wantRaws := []string{"bad0", "bad1", "bad2", "bad3"}
	for i, b := range out.BadLines() {
		if b.Raw != wantRaws[i] {
			t.Fatalf("bad line %d = %+v", i, b)
		}
	}
}

func TestApplyOpsBatchAtomicAndSequential(t *testing.T) {
	raw := `{"id":"n1a0","rev":1,"type":"markdown","text":"old"}
bad
{"id":"n2b4","rev":1,"type":"markdown","text":"B"}
`
	doc := testBoard(raw)
	ops := []Op{
		{Op: "update", ID: "n1a0", Rev: 1, Text: "new"},
		{Op: "insert", After: "n1a0", Type: TypeMarkdown, Text: "ins"},
		{Op: "update", ID: "n2b4", Rev: 99, Text: "boom"},
	}
	out, err := ApplyOps(doc, ops)
	requireSharedErr(t, err, shared.CodeConflict)
	requireConflictNode(t, err, Node{ID: "n2b4", Rev: 1, Type: TypeMarkdown, Text: "B"})
	if out != nil {
		t.Fatalf("failed batch returned doc: %+v", out)
	}
	if got := string(SerializeBoard(doc)); got != raw {
		t.Fatalf("batch failure mutated input:\n%s", got)
	}

	// A later failure rolls back an earlier insert too.
	_, err = ApplyOps(doc, []Op{
		{Op: "insert", Type: TypeMarkdown, Text: "x"},
		{Op: "move", ID: "n9999"},
	})
	requireSharedErr(t, err, shared.CodeNotFound)
	if got := string(SerializeBoard(doc)); got != raw {
		t.Fatalf("batch failure mutated input:\n%s", got)
	}
	_, err = ApplyOps(doc, []Op{{Op: "bogus"}})
	requireSharedErr(t, err, shared.CodeBadArg)
	_, err = ApplyOps(doc, nil)
	if err != nil {
		t.Fatalf("empty batch: %v", err)
	}

	// Ops in one batch see the state produced by earlier ops in the same batch.
	base := testBoard(`{"id":"n1a0","rev":1,"type":"markdown","text":"a"}` + "\n")
	seq, err := ApplyOpsWithIDGen(base, []Op{
		{Op: "insert", After: "n1a0", Type: TypeMarkdown, Text: "new"},
		{Op: "update", ID: "n0009", Rev: 1, Text: "updated"},
		{Op: "update", ID: "n0009", Rev: 2, Type: TypeLink, URL: "/u"},
		{Op: "move", ID: "n0009", Before: "n1a0"},
		{Op: "delete", ID: "n1a0", Rev: 1},
	}, func() string { return "n0009" })
	if err != nil {
		t.Fatalf("sequential batch: %v", err)
	}
	nodes := seq.Nodes()
	if len(nodes) != 1 || nodes[0] != (Node{ID: "n0009", Rev: 3, Type: TypeLink, URL: "/u"}) {
		t.Fatalf("sequential result = %+v", nodes)
	}
	if got := string(SerializeBoard(base)); got != `{"id":"n1a0","rev":1,"type":"markdown","text":"a"}`+"\n" {
		t.Fatalf("sequential batch mutated input: %s", got)
	}
}

func TestExtractText(t *testing.T) {
	raw := `{"id":"n1a0","rev":1,"type":"markdown","text":"Alpha **bold**"}
{"id":"n2b4","rev":1,"type":"mermaid","text":"flowchart LR\nA --> B"}
{"id":"n3c8","rev":1,"type":"link","url":"https://hidden.example/secret"}
{"id":"n4d5","rev":1,"type":"image","url":"/img/secret.png"}
{"id":"n5e6","rev":1,"type":"markdown","text":"Omega"}
raw-secret-bad-line
`
	doc := testBoard(raw)
	want := "Alpha **bold**\nflowchart LR\nA --> B\nOmega"
	if got := ExtractText(doc); got != want {
		t.Fatalf("ExtractText = %q, want %q", got, want)
	}
	text := ExtractText(doc)
	for _, unwanted := range []string{"hidden.example", "/img/secret.png", "raw-secret-bad-line", `"id"`, "mermaid"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("ExtractText contains %q: %q", unwanted, text)
		}
	}
	if got := NodeText(Node{Type: TypeMarkdown, Text: "x"}); got != "x" {
		t.Fatalf("NodeText markdown = %q", got)
	}
	if got := NodeText(Node{Type: TypeLink, URL: "/u"}); got != "" {
		t.Fatalf("NodeText link = %q", got)
	}
	if got := ExtractText(nil); got != "" {
		t.Fatalf("ExtractText(nil) = %q", got)
	}
}

func TestBoardParseRejectsInvalidUTF8AndUnpairedSurrogates(t *testing.T) {
	t.Run("invalid utf8 bytes preserved", func(t *testing.T) {
		invalidLine := append([]byte(`{"id":"n1a0","rev":1,"type":"markdown","text":"bad`), 0xff)
		invalidLine = append(invalidLine, []byte(`byte"}`)...)
		goodLine := []byte(`{"id":"n2b4","rev":1,"type":"markdown","text":"good"}`)
		raw := bytes.Join([][]byte{invalidLine, goodLine}, []byte("\n"))
		raw = append(raw, '\n')

		doc := ParseBoard(raw)
		nodes := doc.Nodes()
		if len(nodes) != 1 || nodes[0].ID != "n2b4" || nodes[0].Text != "good" {
			t.Fatalf("nodes = %+v, want only n2b4", nodes)
		}
		bad := doc.BadLines()
		if len(bad) != 1 || bad[0].Line != 1 || bad[0].Kind != BadLineInvalidUTF8 {
			t.Fatalf("bad lines = %+v, want one invalid_utf8 at line 1", bad)
		}
		if !bytes.Equal([]byte(bad[0].Raw), invalidLine) {
			t.Fatalf("bad raw = %q, want original bytes %q", []byte(bad[0].Raw), invalidLine)
		}
		out := SerializeBoard(doc)
		if !bytes.Equal(out, raw) {
			t.Fatalf("serialize changed invalid line bytes:\n%q\nwant:\n%q", out, raw)
		}
		if bytes.Contains(out, []byte("\uFFFD")) {
			t.Fatalf("serialize replaced invalid byte with U+FFFD: %q", out)
		}
		again := ParseBoard(out)
		if len(again.Nodes()) != 1 || len(again.BadLines()) != 1 || !bytes.Equal(SerializeBoard(again), raw) {
			t.Fatalf("reparse not stable: nodes=%+v bad=%+v", again.Nodes(), again.BadLines())
		}
	})

	t.Run("unpaired surrogate escapes preserved", func(t *testing.T) {
		lines := []string{
			`{"id":"n3c8","rev":1,"type":"markdown","text":"high \uD800 alone"}`,
			`{"id":"n4d5","rev":1,"type":"markdown","text":"low \uDC00 alone"}`,
			`{"id":"n5e6","rev":1,"type":"markdown","text":"high \uD800 then \u0041"}`,
			`{"id":"n6f7","rev":1,"type":"markdown","text":"ok \uD83D\uDE00 pair"}`,
			`{"id":"n7a8","rev":1,"type":"markdown","text":"literal \\uD800 not escape"}`,
		}
		raw := strings.Join(lines, "\n") + "\n"
		doc := ParseBoard([]byte(raw))
		nodes := doc.Nodes()
		if len(nodes) != 2 {
			t.Fatalf("nodes = %+v, want only valid pair + escaped backslash nodes", nodes)
		}
		if nodes[0].ID != "n6f7" || nodes[0].Text != "ok 😀 pair" {
			t.Fatalf("surrogate pair node = %+v", nodes[0])
		}
		if nodes[1].ID != "n7a8" || nodes[1].Text != `literal \uD800 not escape` {
			t.Fatalf("escaped backslash node = %+v", nodes[1])
		}
		bad := doc.BadLines()
		if len(bad) != 3 {
			t.Fatalf("bad lines = %+v, want 3", bad)
		}
		for i, wantLine := range []int{1, 2, 3} {
			if bad[i].Line != wantLine || bad[i].Kind != BadLineInvalidJSON || bad[i].Raw != lines[wantLine-1] {
				t.Fatalf("bad[%d] = %+v, want line %d raw %q", i, bad[i], wantLine, lines[wantLine-1])
			}
		}
		out := SerializeBoard(doc)
		for _, badRaw := range lines[:3] {
			if !strings.Contains(string(out), badRaw+"\n") {
				t.Fatalf("serialized output lost bad line %q:\n%s", badRaw, out)
			}
		}
		if strings.Contains(string(out), "\uFFFD") {
			t.Fatalf("serialized output contains replacement char: %q", out)
		}
		for _, id := range []string{"n3c8", "n4d5", "n5e6"} {
			if _, ok := doc.NodeByID(id); ok {
				t.Fatalf("bad-line id %s appeared as a node", id)
			}
		}
		again := ParseBoard(out)
		if len(again.Nodes()) != 2 || len(again.BadLines()) != 3 || !bytes.Equal(SerializeBoard(again), out) {
			t.Fatalf("surrogate reparse not stable: nodes=%+v bad=%+v", again.Nodes(), again.BadLines())
		}
	})
}
