package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// Permanent engineering guardrails (see apps/shared/mygo/AGENTS.md and docs/adr/).
// Note: where an invariant overlaps with historical regression tests (e.g. round4_test.go),
// invariants_test.go is the authoritative long-term contract.

func parseMyGoFiles(t *testing.T, pattern string, excludeTests bool) (*token.FileSet, map[string]*ast.File) {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %q: %v", pattern, err)
	}
	fset := token.NewFileSet()
	files := make(map[string]*ast.File, len(matches))
	for _, path := range matches {
		if excludeTests && strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		files[path] = f
	}
	if len(files) == 0 {
		t.Fatalf("no files matched pattern %q", pattern)
	}
	return fset, files
}

// TestInvariantNoInWindowToast enforces ADR 002: no in-window toast helpers or
// success toast banners in production MyGo code.
func TestInvariantNoInWindowToast(t *testing.T) {
	fset, files := parseMyGoFiles(t, "*.go", true)
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.Ident:
				low := strings.ToLower(node.Name)
				if strings.Contains(low, "toast") {
					pos := fset.Position(node.Pos())
					t.Errorf("%s:%d: forbidden in-window toast identifier %q (ADR 002)", pos.Filename, pos.Line, node.Name)
				}
			case *ast.CallExpr:
				// Blocking error/upgrade/admin-notice banners are allowed; success-tone banners are forbidden.
				if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "uiBanner" && len(node.Args) > 0 {
					if arg, ok := node.Args[0].(*ast.Ident); ok && arg.Name == "toneSuccess" {
						pos := fset.Position(node.Pos())
						t.Errorf("%s:%d: forbidden toneSuccess uiBanner (use inline muted text per ADR 002)", pos.Filename, pos.Line)
					}
				}
			}
			return true
		})
	}
}

func isDisallowedEmoji(r rune) bool {
	if r == 0xFE0F || r == 0x200D { // emoji variation selector / ZWJ
		return true
	}
	if r >= 0x1F300 && r <= 0x1FAFF { // pictographs, emoticons, symbols, transport
		return true
	}
	if r >= 0x2600 && r <= 0x26FF {
		return true
	}
	if r >= 0x2700 && r <= 0x27BF {
		// Allow plain non-emoji UI glyphs if ever used in text; reject dingbat emoji.
		switch r {
		case '✓', '✕':
			return false
		default:
			return true
		}
	}
	return false
}

// TestInvariantNoEmojiInViews enforces ADR 001: view-layer strings must not
// contain Emoji (use vector SVG icons in icons.go instead).
func TestInvariantNoEmojiInViews(t *testing.T) {
	patterns := []string{"view_*.go", "components.go", "theme.go"}
	for _, pat := range patterns {
		fset, files := parseMyGoFiles(t, pat, true)
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				val, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				for _, r := range val {
					if isDisallowedEmoji(r) {
						pos := fset.Position(lit.Pos())
						t.Errorf("%s:%d: disallowed Emoji rune U+%04X in view string %q (ADR 001)", pos.Filename, pos.Line, r, val)
						break
					}
				}
				return true
			})
		}
	}
}

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func isLocalizedCall(call *ast.CallExpr) bool {
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		switch fn.Sel.Name {
		case "tr", "trFn", "trPeek":
			return true
		}
	case *ast.Ident:
		if fn.Name == "tr" {
			return true
		}
	}
	return false
}

// TestInvariantViewChineseStringsLocalized verifies every Chinese string literal
// in view_*.go passes through trFn/tr/trPeek unless it is an explicit backend
// sentinel comparison.
func TestInvariantViewChineseStringsLocalized(t *testing.T) {
	// Whitelist: non-displayed backend protocol sentinel comparisons / fallback keys
	// that are immediately passed into a.trPeek(p) (never rendered raw).
	protocolSentinelWhitelist := map[string]bool{
		"当前网络待选择": true, // compared against cf.AddressEditor.Placeholder before calling a.trPeek(...)
	}
	localizedFallbackWhitelist := map[string]bool{
		"待选择": true, // view_settings.go fallback assignment `p = "待选择"; return a.trPeek(p)`
	}

	fset, files := parseMyGoFiles(t, "view_*.go", true)
	for _, f := range files {
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
				return false
			}
			stack = append(stack, n)

			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil || !containsHan(val) {
				return true
			}

			// Check direct parent in AST stack.
			var parent ast.Node
			if len(stack) >= 2 {
				parent = stack[len(stack)-2]
			}
			if call, ok := parent.(*ast.CallExpr); ok && isLocalizedCall(call) {
				return true
			}
			// Allow protocol sentinel comparison (e.g. ed.Placeholder == "当前网络待选择").
			if bin, ok := parent.(*ast.BinaryExpr); ok && (bin.Op == token.EQL || bin.Op == token.NEQ) && protocolSentinelWhitelist[val] {
				return true
			}
			// Allow whitelisted fallback assignment passed into a.trPeek(p).
			if _, ok := parent.(*ast.AssignStmt); ok && localizedFallbackWhitelist[val] {
				return true
			}

			pos := fset.Position(lit.Pos())
			t.Errorf("%s:%d: raw Chinese literal %q in view layer bypasses trFn/tr/trPeek", pos.Filename, pos.Line, val)
			return true
		})
	}
}

// TestInvariantMainWindowLayoutAndSpeedTestLinks enforces permanent layout and
// speedtest link-set invariants:
//  1. Main window view() has zero outer ui.ScrollView() wrapper.
//  2. Diagnostics box in mainPanelView() has two branches:
//     - collapsed summary uses fixed s.Height(84)
//     - expanded detail uses elastic s.Grow(1) (no MaxHeight)
//  3. allSpeedTestLinks and speedTestTargetParam include "cloudflare-http".
func TestInvariantMainWindowLayoutAndSpeedTestLinks(t *testing.T) {
	fset, files := parseMyGoFiles(t, "view_main.go", true)
	f := files["view_main.go"]

	var foundView, foundMainPanel bool
	var foundCollapsedFixed84, foundExpandedGrow1 bool
	var diagScrollCount int
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		switch fn.Name.Name {
		case "view":
			foundView = true
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ScrollView" {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: main window view() must not wrap body in outer ui.ScrollView()", pos.Filename, pos.Line)
				}
				return true
			})
		case "mainPanelView":
			foundMainPanel = true
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && id.Name == "styleDangerTxt" {
					pos := fset.Position(id.Pos())
					t.Errorf("%s:%d: mainPanelView must not render error text with styleDangerTxt in status/KV area (route errors to diagnostics box)", pos.Filename, pos.Line)
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Style" {
					return true
				}
				recvCall, ok := sel.X.(*ast.CallExpr)
				if !ok {
					return true
				}
				recvSel, ok := recvCall.Fun.(*ast.SelectorExpr)
				if !ok || recvSel.Sel.Name != "ScrollView" {
					return true
				}
				diagScrollCount++
				hasFixedHeight84 := false
				hasGrow1 := false
				for _, arg := range call.Args {
					ac, ok := arg.(*ast.CallExpr)
					if !ok {
						continue
					}
					asel, ok := ac.Fun.(*ast.SelectorExpr)
					if !ok {
						continue
					}
					switch asel.Sel.Name {
					case "Height":
						if len(ac.Args) == 1 {
							if lit, ok := ac.Args[0].(*ast.BasicLit); ok && lit.Value == "84" {
								hasFixedHeight84 = true
							}
						}
					case "Grow":
						if len(ac.Args) == 1 {
							if lit, ok := ac.Args[0].(*ast.BasicLit); ok && lit.Value == "1" {
								hasGrow1 = true
							}
						}
					case "MaxHeight":
						pos := fset.Position(ac.Pos())
						t.Errorf("%s:%d: diagnostics ScrollView must not use magic MaxHeight", pos.Filename, pos.Line)
					}
				}
				switch {
				case hasFixedHeight84 && !hasGrow1:
					foundCollapsedFixed84 = true
				case hasGrow1 && !hasFixedHeight84:
					foundExpandedGrow1 = true
				default:
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: diagnostics ScrollView must be either collapsed s.Height(84) or expanded s.Grow(1)", pos.Filename, pos.Line)
				}
				return true
			})
		}
	}
	if !foundView || !foundMainPanel || diagScrollCount != 2 || !foundCollapsedFixed84 || !foundExpandedGrow1 {
		t.Fatalf("expected view=%v mainPanelView=%v diagScrollCount=%d collapsedFixed84=%v expandedGrow1=%v in view_main.go",
			foundView, foundMainPanel, diagScrollCount, foundCollapsedFixed84, foundExpandedGrow1)
	}

	if !slices.Contains(allSpeedTestLinks, "cloudflare-http") {
		t.Fatalf("allSpeedTestLinks must contain cloudflare-http, got %v", allSpeedTestLinks)
	}
	if got := speedTestTargetParam(allSpeedTestLinks); !strings.Contains(got, "cloudflare-http") {
		t.Fatalf("speedTestTargetParam(allSpeedTestLinks) = %q must include cloudflare-http", got)
	}
}
