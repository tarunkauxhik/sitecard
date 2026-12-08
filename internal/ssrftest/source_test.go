package ssrftest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
)

func TestOutboundNetworkUsesNetguard(t *testing.T) {
	repo := os.DirFS("../..")
	if _, err := fs.Stat(repo, "go.mod"); err != nil {
		t.Fatalf("find repository root: %v", err)
	}
	files := token.NewFileSet()
	err := fs.WalkDir(repo, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch {
			case name == "internal/netguard", name == ".git", entry.Name() == "node_modules", entry.Name() == ".next":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		source, err := fs.ReadFile(repo, name)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(files, name, source, 0)
		if err != nil {
			return err
		}
		checkNetworkSource(t, files, file)
		return nil
	})
	if err != nil {
		t.Fatalf("scan Go source: %v", err)
	}
}

func checkNetworkSource(t *testing.T, files *token.FileSet, file *ast.File) {
	t.Helper()
	imports := make(map[string]string)
	for _, spec := range file.Imports {
		packagePath, _ := strconv.Unquote(spec.Path.Value)
		if packagePath != "net/http" && packagePath != "net" {
			continue
		}
		name := path.Base(packagePath)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = packagePath
	}
	packageOf := func(expr ast.Expr) string {
		if name, ok := expr.(*ast.Ident); ok && name.Obj == nil {
			return imports[name.Name]
		}
		return ""
	}
	for node := range ast.Preorder(file) {
		var violation string
		switch node := node.(type) {
		case *ast.SelectorExpr:
			pkg, name := packageOf(node.X), node.Sel.Name
			if (pkg == "net/http" && (name == "Get" || name == "Post" || name == "Head" || name == "DefaultClient" || name == "DefaultTransport")) ||
				(pkg == "net" && (name == "Dial" || name == "DialTimeout")) {
				violation = path.Base(pkg) + "." + name
			}
		case *ast.CompositeLit:
			client, ok := node.Type.(*ast.SelectorExpr)
			if ok && client.Sel.Name == "Client" && packageOf(client.X) == "net/http" &&
				!hasClientTransport(node) && !isLoopbackHealthClient(files.Position(node.Pos()).Filename, node) {
				violation = "http.Client without a transport"
			}
		}
		if violation != "" {
			t.Errorf("%s: %s violates AGENTS.md: every outbound HTTP request or DNS lookup to a user-supplied host must go through internal/netguard", files.Position(node.Pos()), violation)
		}
	}
}

func hasClientTransport(client *ast.CompositeLit) bool {
	transport := clientField(client, "Transport")
	value, isIdent := transport.(*ast.Ident)
	return transport != nil && (!isIdent || value.Name != "nil")
}

func isLoopbackHealthClient(filename string, client *ast.CompositeLit) bool {
	// The container healthcheck uses a fixed loopback URL and disables redirects.
	return filename == "services/api/cmd/healthcheck/main.go" && len(client.Elts) == 2 &&
		clientField(client, "Timeout") != nil && clientField(client, "CheckRedirect") != nil
}

func clientField(client *ast.CompositeLit, fieldName string) ast.Expr {
	for _, field := range client.Elts {
		if pair, ok := field.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok && key.Name == fieldName {
				return pair.Value
			}
		}
	}
	return nil
}
