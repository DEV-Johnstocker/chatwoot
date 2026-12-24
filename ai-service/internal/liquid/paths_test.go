package liquid

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// reading are the functions that only read messages.
var reading = []string{
	"internal/chatwoot/gaps.go messages",
	"internal/chatwoot/inbox.go messages",
	"internal/chatwoot/reader.go RecentTurns",
	"internal/chatwoot/recent.go LatestMessages",
}

// TestEveryMessageIsMadePlain finds each function in ai-service that names a
// messages address, of Chatwoot or of Meta, whose messages come back to
// Chatwoot as echoes. It must call Plain, or be known to only read.
//
// It reads names, not what the code does, so it cannot see:
//   - an address kept in a constant or variable outside the function, or put
//     together from parts that do not hold "/messages";
//   - a message sent through an address with another name;
//   - whether Plain is given the text that is sent: a function that calls it
//     for one text passes, also when it sends a second one or adds to the text
//     afterwards;
//   - a limit counted before Plain adds its spaces.
//
// A new way to send therefore needs a test of its own of what it sends, like
// those in internal/chatwoot/plain_test.go.
func TestEveryMessageIsMadePlain(t *testing.T) {
	// Arrange
	var senders, readers []string

	// Act
	eachFunction(t, func(name string, fn *ast.FuncDecl) {
		address, plain := messageUse(fn)
		switch {
		case !address:
		case plain:
			senders = append(senders, name)
		case slices.Contains(reading, name):
			readers = append(readers, name)
		default:
			t.Errorf("%s uses a messages address without liquid.Plain", name)
		}
	})

	// Assert: the search itself finds what is there.
	for _, want := range []string{
		"internal/chatwoot/client.go SendMessage", "internal/chatwoot/client.go SendPrivateNote",
		"internal/chatwoot/attachment.go SendAttachment", "internal/chatwoot/inbox_write.go Post",
		"internal/comments/graph.go SendPrivateReply",
	} {
		if !slices.Contains(senders, want) {
			t.Errorf("%s was not found among the senders %q", want, senders)
		}
	}
	if len(readers) != len(reading) {
		t.Errorf("found %q, listed %q", readers, reading)
	}
}

// messageUse reports whether fn names a messages address and calls Plain.
func messageUse(fn *ast.FuncDecl) (address, plain bool) {
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			text, err := strconv.Unquote(n.Value)
			address = address || err == nil && n.Kind == token.STRING && strings.Contains(text, "/messages")
		case *ast.SelectorExpr:
			pkg, ok := n.X.(*ast.Ident)
			plain = plain || ok && pkg.Name == "liquid" && n.Sel.Name == "Plain"
		}
		return true
	})
	return address, plain
}

// eachFunction calls look for every function outside the tests.
func eachFunction(t *testing.T, look func(name string, fn *ast.FuncDecl)) {
	t.Helper()
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				look(filepath.ToSlash(name)+" "+fn.Name.Name, fn)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
