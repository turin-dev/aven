package notify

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

// TestKnownKindsMatchesEmittedKinds는 코드에서 이벤트 버스로 내는 kind를 소스에서 모아 KnownKinds와 비교한다.
//
// events.Bus의 Emit·EmitNamed에서 시작해, kind를 매개변수로 받아 넘기는 함수(m.emit, emitDB, sandboxEvent 등)를 따라가며
// 서버 백업은 프로젝트가 없어 버스 대신 serverbackup.Runner.Notify로 낸다: 거기서도 시작한다.
// 호출마다 kind 인자의 문자열을 찾는다. 인자가 변수면 같은 함수 안의 대입을, 함수 호출의 결과면 그 함수의 return을,
// 필드(step.Kind)면 같은 패키지의 표를 본다. 찾지 못하면 실패한다: 이 테스트가 읽을 수 있는 모양으로 쓰거나 resolve를 넓힌다.
func TestKnownKindsMatchesEmittedKinds(t *testing.T) {
	a := loadKindAudit(t)
	emitted := map[string]string{"notification.test": "notifier.go"} // 버스를 거치지 않는 시험 전송
	// 서버 백업은 프로젝트가 없어 버스 대신 DispatchServer로 보낸다. kind는 그 패키지의 Kind* 상수다.
	for _, f := range a.files["serverbackup"] {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, sp := range gd.Specs {
				vs := sp.(*ast.ValueSpec)
				for i, id := range vs.Names {
					if strings.HasPrefix(id.Name, "Kind") && i < len(vs.Values) {
						for _, k := range a.resolve(kindFunc{pkg: "serverbackup"}, vs.Values[i], 0) {
							emitted[k] = "serverbackup." + id.Name
						}
					}
				}
			}
		}
	}
	seen := map[string]bool{}
	for queue := []sink{{"Emit", 4}, {"EmitNamed", 5}, {"TryEmitNamed", 5}, {"Notify", 0}}; len(queue) > 0; queue = queue[1:] {
		sk := queue[0]
		for _, fn := range a.funcs {
			if fn.pkg == "events" {
				continue // 버스 자신
			}
			ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || calleeName(call) != sk.name || len(call.Args) <= sk.arg {
					return true
				}
				arg := call.Args[sk.arg]
				where := a.fset.Position(call.Pos()).String()
				if id, ok := arg.(*ast.Ident); ok {
					if i := paramIndex(fn.decl, id.Name); i >= 0 {
						key := fn.decl.Name.Name + "/" + strconv.Itoa(i)
						if !seen[key] {
							seen[key] = true
							queue = append(queue, sink{fn.decl.Name.Name, i})
						}
						return true
					}
				}
				ks := a.resolve(fn, arg, 0)
				if len(ks) == 0 {
					t.Errorf("%s: 이벤트 kind를 소스에서 찾을 수 없습니다", where)
				}
				for _, k := range ks {
					emitted[k] = where
				}
				return true
			})
		}
	}
	if len(emitted) < 50 {
		t.Fatalf("이벤트를 %d개만 찾았습니다: 검사가 동작하지 않습니다", len(emitted))
	}
	for k, where := range emitted {
		if !slices.Contains(KnownKinds, k) {
			t.Errorf("%s: %q를 내지만 KnownKinds에 없습니다", where, k)
		}
	}
	for i, k := range KnownKinds {
		if emitted[k] == "" {
			t.Errorf("KnownKinds의 %q를 내는 코드가 없습니다", k)
		}
		if slices.Index(KnownKinds, k) != i {
			t.Errorf("KnownKinds에 %q가 두 번 있습니다", k)
		}
	}
}

// sink는 kind를 arg번째 인자로 받는 함수다.
type sink struct {
	name string
	arg  int
}

type kindFunc struct {
	pkg  string
	decl *ast.FuncDecl
}

type kindAudit struct {
	fset  *token.FileSet
	funcs []kindFunc
	files map[string][]*ast.File // 패키지 이름 → 파일
}

func loadKindAudit(t *testing.T) *kindAudit {
	t.Helper()
	a := &kindAudit{fset: token.NewFileSet(), files: map[string][]*ast.File{}}
	for _, root := range []string{"../../internal", "../../cmd/aven-server"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(a.fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			// 이벤트 버스를 쓰지 않는 같은 이름의 함수(netlog의 Emit, avenql의 emit)는 뺀다.
			if pkg := f.Name.Name; pkg == "netlog" || pkg == "avenql" {
				return nil
			}
			a.files[f.Name.Name] = append(a.files[f.Name.Name], f)
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					a.funcs = append(a.funcs, kindFunc{f.Name.Name, fd})
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func calleeName(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

func paramIndex(fd *ast.FuncDecl, name string) int {
	i := 0
	for _, f := range fd.Type.Params.List {
		for _, n := range f.Names {
			if n.Name == name {
				return i
			}
			i++
		}
	}
	return -1
}

func eventKind(s string) bool {
	return ValidPattern(s) && strings.Contains(s, ".") && !strings.Contains(s, "*")
}

// resolve는 식 e가 가질 수 있는 kind 문자열들이다.
func (a *kindAudit) resolve(fn kindFunc, e ast.Expr, depth int) []string {
	if depth > 4 {
		return nil
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(x.Value); err == nil && eventKind(s) {
			return []string{s}
		}
	case *ast.CallExpr:
		return a.returned(fn.pkg, calleeName(x), 0, depth)
	case *ast.SelectorExpr: // step.Kind: 같은 패키지의 표에 있는 kind 문자열
		var out []string
		for _, f := range a.files[fn.pkg] {
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.VAR || !hasField(gd, x.Sel.Name) {
					continue
				}
				ast.Inspect(gd, func(n ast.Node) bool {
					if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
						out = append(out, a.resolve(fn, l, depth+1)...)
					}
					return true
				})
			}
		}
		return out
	case *ast.Ident:
		var out []string
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			switch s := n.(type) {
			case *ast.AssignStmt:
				for i, l := range s.Lhs {
					if id, ok := l.(*ast.Ident); !ok || id.Name != x.Name {
						continue
					}
					if len(s.Rhs) == len(s.Lhs) {
						out = append(out, a.resolve(fn, s.Rhs[i], depth+1)...)
					} else if c, ok := s.Rhs[0].(*ast.CallExpr); ok {
						out = append(out, a.returned(fn.pkg, calleeName(c), i, depth)...)
					}
				}
			case *ast.ValueSpec:
				for i, id := range s.Names {
					if id.Name == x.Name && i < len(s.Values) {
						out = append(out, a.resolve(fn, s.Values[i], depth+1)...)
					}
				}
			}
			return true
		})
		if out != nil {
			return out
		}
		for _, f := range a.files[fn.pkg] { // 패키지 상수
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, sp := range gd.Specs {
					vs := sp.(*ast.ValueSpec)
					for i, id := range vs.Names {
						if id.Name == x.Name && i < len(vs.Values) {
							out = append(out, a.resolve(fn, vs.Values[i], depth+1)...)
						}
					}
				}
			}
		}
		return out
	}
	return nil
}

func hasField(n ast.Node, name string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if st, ok := n.(*ast.StructType); ok {
			for _, f := range st.Fields.List {
				for _, id := range f.Names {
					found = found || id.Name == name
				}
			}
		}
		return !found
	})
	return found
}

// returned는 pkg의 함수 name이 i번째 결과로 돌려주는 kind들이다.
func (a *kindAudit) returned(pkg, name string, i, depth int) []string {
	var out []string
	for _, fn := range a.funcs {
		if fn.pkg != pkg || fn.decl.Name.Name != name {
			continue
		}
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			if r, ok := n.(*ast.ReturnStmt); ok && i < len(r.Results) {
				out = append(out, a.resolve(fn, r.Results[i], depth+1)...)
			}
			return true
		})
	}
	return out
}

func TestMatchLegacyBackupFailed(t *testing.T) {
	for _, tc := range []struct {
		pat, kind string
		want      bool
	}{
		{"backup.failed", "volume.backup.failed", true},
		{"backup.failed", "dbbackup.failed", true},
		{"backup.*", "volume.backup.failed", true},
		{"backup.*", "dbbackup.failed", true},
		{"backup.failed", "backup.done", false},
		{"backup.failed", "backup.restore_failed", false},
		{"backup.failed", "dbbackup.restore_failed", false},
		{"dbbackup.failed", "volume.backup.failed", false},
		{"deploy.*", "dbbackup.failed", false},
	} {
		if got := Match([]string{tc.pat}, tc.kind); got != tc.want {
			t.Errorf("Match(%q, %q) = %v", tc.pat, tc.kind, got)
		}
	}
}
