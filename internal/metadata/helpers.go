// Copyright 2025 Ehab Terra, 2025-2026 Anton Starikov
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package metadata

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"
)

// ScopeExported and ScopeUnexported are the sentinel strings stored in a
// Field/Type/Method Scope (via getScope). They are exported so schema consumers
// can decide field visibility from the SAME source of truth — e.g. the OpenAPI
// generator drops unexported fields, which encoding/json never marshals.
const (
	ScopeExported   = "exported"
	ScopeUnexported = "unexported"

	defaultScopeExported   = ScopeExported
	defaultScopeUnexported = ScopeUnexported
)

// getTypeName extracts a flattened type-name string from an AST expression.
//
// It is RETAINED for non-schema consumers only (T027): the call graph
// (receiver/argument type strings via SetType, used for matching and
// callArgToString's string-based body/param type derivation) and diagnostics.
// Schema generation no longer reads its output — struct fields and embeds carry a
// lossless *TypeRef (TestEveryStructFieldHasTypeRef enforces this), and the schema
// pipeline derives every type from the TypeRef tree. Do NOT reintroduce it into
// schema derivation; it is lossy (drops fixed-array lengths, multi-parameter
// generics, and full package paths). Retiring it from the body/param path as well
// requires moving callArgToString and origin tracing onto the tree.
//
//nolint:gocyclo // AST type name extraction with multiple node types
func getTypeName(nd ast.Node, info *types.Info) string {
	if nd == nil {
		return ""
	}

	switch t := nd.(type) {
	case *ast.TypeSpec:
		var list string

		if t.TypeParams != nil {
			list = getTypeName(t.TypeParams, info)
		}

		return t.Name.Name + list
	case *ast.FieldList:
		var result []byte
		for _, item := range t.List {
			for _, name := range item.Names {
				result = append(result, []byte(name.Name+", ")...)
			}
		}
		return fmt.Sprintf("[%s]", strings.TrimSuffix(string(result), ", "))
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + getTypeName(t.X, info)
	case *ast.IndexExpr:
		return fmt.Sprintf("%s[%s]", getTypeName(t.X, info), getTypeName(t.Index, info))
	case *ast.SelectorExpr:
		if x, ok := t.X.(*ast.Ident); ok {
			if obj := info.ObjectOf(x); obj != nil {
				if pkg, ok := obj.(*types.PkgName); ok {
					return pkg.Imported().Path() + "." + t.Sel.Name
				}
				return obj.Name() + "." + t.Sel.Name
			}
			return x.Name + "." + t.Sel.Name
		}
		return t.Sel.Name
	case *ast.ArrayType:
		return "[]" + getTypeName(t.Elt, info)
	case *ast.MapType:
		return "map[" + getTypeName(t.Key, info) + "]" + getTypeName(t.Value, info)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.StructType:
		// For nested struct types, we'll return a placeholder
		// The actual structure will be captured in the Field.NestedType
		return "struct{}"
	case *ast.FuncType:
		return "func"
	case *ast.ChanType:
		switch t.Dir {
		case ast.SEND:
			return "chan<- " + getTypeName(t.Value, info)
		case ast.RECV:
			return "<-chan " + getTypeName(t.Value, info)
		}
		return "chan " + getTypeName(t.Value, info)
	}
	return ""
}

// getPosition returns a string representation of a position
// repoRoot caches the repository/module root for stripping absolute paths.
// Set via SetRepoRoot() by the engine before metadata generation.
var repoRoot string

// SetRepoRoot sets the repository root prefix to strip from source positions,
// making all paths in metadata relative and portable across machines.
func SetRepoRoot(root string) {
	if root != "" && !strings.HasSuffix(root, "/") {
		root += "/"
	}
	repoRoot = root
}

func getPosition(pos token.Pos, fset *token.FileSet) string {
	if !pos.IsValid() || fset == nil {
		return ""
	}
	p := fset.Position(pos).String()
	if repoRoot != "" {
		p = strings.TrimPrefix(p, repoRoot)
	}
	return p
}

// getFuncPosition returns the position of a function declaration
func getFuncPosition(fn *ast.FuncDecl, fset *token.FileSet) string {
	if fn == nil {
		return ""
	}
	return getPosition(fn.Pos(), fset)
}

// getVarPosition returns the position of a variable identifier
func getVarPosition(ident *ast.Ident, fset *token.FileSet) string {
	if ident == nil {
		return ""
	}
	return getPosition(ident.Pos(), fset)
}

// getComments extracts comments from AST nodes
func getComments(node ast.Node) string {
	if node == nil {
		return ""
	}

	switch n := node.(type) {
	case *ast.FuncDecl:
		if n.Doc != nil {
			return strings.TrimSpace(n.Doc.Text())
		}
	case *ast.GenDecl:
		if n.Doc != nil {
			return strings.TrimSpace(n.Doc.Text())
		}
	case *ast.Field:
		var comments []string
		if n.Doc != nil {
			comments = append(comments, strings.TrimSpace(n.Doc.Text()))
		}
		if n.Comment != nil {
			comments = append(comments, strings.TrimSpace(n.Comment.Text()))
		}
		return strings.Join(comments, "\n")
	case *ast.TypeSpec:
		var comments []string
		if n.Doc != nil {
			comments = append(comments, strings.TrimSpace(n.Doc.Text()))
		}
		if n.Comment != nil {
			comments = append(comments, strings.TrimSpace(n.Comment.Text()))
		}
		return strings.Join(comments, "\n")
	case *ast.ValueSpec:
		var comments []string
		if n.Doc != nil {
			comments = append(comments, strings.TrimSpace(n.Doc.Text()))
		}
		if n.Comment != nil {
			comments = append(comments, strings.TrimSpace(n.Comment.Text()))
		}
		return strings.Join(comments, "\n")
	}
	return ""
}

// getFieldTag extracts the tag from a struct field
func getFieldTag(field *ast.Field) string {
	if field == nil || field.Tag == nil {
		return ""
	}
	// Remove quotes from the tag
	tag := field.Tag.Value
	if len(tag) >= 2 && tag[0] == '`' && tag[len(tag)-1] == '`' {
		return tag[1 : len(tag)-1]
	}
	if len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' {
		return tag[1 : len(tag)-1]
	}
	return tag
}

// jsonTagName parses the `json` directive of a struct tag the way encoding/json
// reads it, returning the explicit name, whether the field is skipped, and
// whether a json tag was present at all. The input is the backtick-stripped tag
// body (as produced by getFieldTag), so reflect.StructTag operates on it
// directly. It mirrors the schema layer's jsonFieldName — replicated here
// because the metadata package must not import internal/spec — and is used by
// the embed branch to honour encoding/json's tag semantics for anonymous
// embedded fields.
//
// As in jsonFieldName, only a BARE `json:"-"` is a skip: `json:"-,"` (trailing
// comma) names a field literally "-" and is NOT skipped, matching
// reflect.StructTag.
func jsonTagName(tag string) (name string, skip bool, present bool) {
	value, ok := reflect.StructTag(tag).Lookup("json")
	if !ok {
		return "", false, false
	}
	if value == "-" {
		return "", true, true
	}
	if i := strings.IndexByte(value, ','); i >= 0 {
		value = value[:i]
	}
	return value, false, true
}

// isExported checks if a name is exported (starts with uppercase)
func isExported(name string) bool {
	if len(name) == 0 {
		return false
	}
	return name[0] >= 'A' && name[0] <= 'Z'
}

// getScope determines the scope of a name
func getScope(name string) string {
	if isExported(name) {
		return defaultScopeExported
	}
	return defaultScopeUnexported
}

// getImportPath extracts the import path from an import spec
func getImportPath(imp *ast.ImportSpec) string {
	if imp == nil || imp.Path == nil {
		return ""
	}
	return strings.Trim(imp.Path.Value, `"`)
}

// getImportAlias extracts the alias from an import spec
func getImportAlias(imp *ast.ImportSpec) string {
	if imp == nil || imp.Name == nil {
		return ""
	}
	return imp.Name.Name
}
