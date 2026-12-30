package spec

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/antst/go-apispec/internal/metadata"
)

// parsedGoDoc holds structured metadata extracted from a GoDoc comment.
type parsedGoDoc struct {
	Summary          string
	Description      string
	FullBody         string
	Example          string
	Deprecated       bool
	DeprecatedReason string
	Params           map[string]string
	RouteTags        []string
	Responses        map[string]string
}

// parseGoDoc parses standard GoDoc comments (English & Chinese) along with
// lightweight Javadoc-style tags (@param, @tag, @throws/@error/@response,
// @return, @example, @deprecated, Deprecated:).
func parseGoDoc(raw string) parsedGoDoc {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return parsedGoDoc{}
	}

	out := parsedGoDoc{
		Params:    make(map[string]string),
		Responses: make(map[string]string),
	}

	lines := strings.Split(cleaned, "\n")
	var bodyLines []string

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "Deprecated:") {
			out.Deprecated = true
			out.DeprecatedReason = strings.TrimSpace(strings.TrimPrefix(line, "Deprecated:"))
			continue
		}
		if strings.HasPrefix(line, "@") {
			tagName, rest := splitFirstToken(line[1:])
			switch strings.ToLower(tagName) {
			case "param":
				pName, pDesc := splitFirstToken(rest)
				if pName != "" && pDesc != "" {
					out.Params[pName] = pDesc
				}
			case "tag", "tags":
				for _, part := range strings.Split(rest, ",") {
					if t := strings.TrimSpace(part); t != "" {
						out.RouteTags = append(out.RouteTags, t)
					}
				}
			case "throws", "error", "response":
				code, desc := splitFirstToken(rest)
				if code != "" && desc != "" {
					out.Responses[code] = desc
				}
			case "example":
				if out.Example == "" && rest != "" {
					out.Example = rest
				}
			case "deprecated":
				out.Deprecated = true
				if rest != "" {
					out.DeprecatedReason = rest
				}
			case "return", "returns":
				if rest != "" {
					out.Responses["200"] = rest
				}
			}
			continue
		}
		bodyLines = append(bodyLines, rawLine)
	}

	body := trimBlankLines(bodyLines)
	out.FullBody = body
	out.Summary, out.Description = splitDocComment(body)
	return out
}

func splitFirstToken(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	idx := strings.IndexFunc(s, unicode.IsSpace)
	if idx < 0 {
		return s, ""
	}
	return s[:idx], strings.TrimSpace(s[idx+1:])
}

func trimBlankLines(lines []string) string {
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.TrimSpace(strings.Join(lines[start:end], "\n"))
}

// applyStructDoc enriches a struct Schema with its GoDoc comment and deprecation status.
func applyStructDoc(schema *Schema, rawComment string) {
	if schema == nil || strings.TrimSpace(rawComment) == "" {
		return
	}
	parsed := parseGoDoc(rawComment)
	if schema.Description == "" && parsed.FullBody != "" {
		schema.Description = parsed.FullBody
	}
	if parsed.Deprecated {
		schema.Deprecated = true
	}
}

// applyFieldDocAndTags enriches a field Schema with GoDoc comments (doc & inline),
// @example / example:"..." tags, default:"..." tags, and Deprecated: notices.
func applyFieldDocAndTags(schema *Schema, rawComment string, rawTag string) {
	if schema == nil {
		return
	}

	parsed := parseGoDoc(rawComment)
	if parsed.FullBody != "" && schema.Description == "" {
		schema.Description = parsed.FullBody
	}
	if parsed.Deprecated {
		schema.Deprecated = true
	}
	if parsed.Example != "" && schema.Example == nil {
		schema.Example = parseTypedLiteral(schema.Type, parsed.Example)
	}

	if rawTag != "" {
		st := reflect.StructTag(rawTag)
		if schema.Description == "" {
			if docTag := st.Get("doc"); docTag != "" {
				schema.Description = docTag
			} else if descTag := st.Get("description"); descTag != "" {
				schema.Description = descTag
			}
		}
		if schema.Example == nil {
			if exTag := st.Get("example"); exTag != "" {
				schema.Example = parseTypedLiteral(schema.Type, exTag)
			}
		}
		if schema.Default == nil {
			if defTag := st.Get("default"); defTag != "" {
				schema.Default = parseTypedLiteral(schema.Type, defTag)
			}
		}
	}
}

func parseTypedLiteral(schemaType, raw string) interface{} {
	switch schemaType {
	case "integer":
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n
		}
	case "number":
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			return f
		}
	case "boolean":
		if b, err := strconv.ParseBool(raw); err == nil {
			return b
		}
	}
	return raw
}

// applyOperationDocEnrichment applies @param, @tag, @throws/@response, and Deprecated:
// metadata parsed from the handler's GoDoc comment onto the OpenAPI Operation.
func applyOperationDocEnrichment(op *Operation, rawComment string) {
	if op == nil || strings.TrimSpace(rawComment) == "" {
		return
	}
	parsed := parseGoDoc(rawComment)
	if parsed.Deprecated {
		op.Deprecated = true
	}
	if len(op.Tags) == 0 && len(parsed.RouteTags) > 0 {
		op.Tags = append([]string(nil), parsed.RouteTags...)
	}
	for i := range op.Parameters {
		if op.Parameters[i].Description != "" {
			continue
		}
		if desc, ok := parsed.Params[op.Parameters[i].Name]; ok && desc != "" {
			op.Parameters[i].Description = desc
		}
	}
	if op.Responses != nil {
		for code, desc := range parsed.Responses {
			if resp, exists := op.Responses[code]; exists && desc != "" {
				resp.Description = desc
				op.Responses[code] = resp
			}
		}
	}
}

// appendEnumComments appends documented enum constant descriptions onto schema.Description.
func appendEnumComments(schema *Schema, goType, pkgName string, meta *metadata.Metadata) {
	if schema == nil || meta == nil {
		return
	}
	entries := collectEnumDocEntries(goType, pkgName, meta)
	if len(entries) == 0 {
		return
	}
	var lines []string
	for _, e := range entries {
		if e.Comment == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("- `%v`: %s", e.Value, e.Comment))
	}
	if len(lines) == 0 {
		return
	}
	legend := strings.Join(lines, "\n")
	if schema.Description == "" {
		schema.Description = legend
	} else {
		schema.Description = schema.Description + "\n" + legend
	}
}

type enumDocEntry struct {
	Value   interface{}
	Comment string
}

func collectEnumDocEntries(goType, pkgName string, meta *metadata.Metadata) []enumDocEntry {
	var goTypePkgName string
	if leaf := metadata.ParseTypeRef(goType).NamedLeaf(); leaf != nil && leaf.Kind == metadata.RefNamed && leaf.Pkg != "" {
		goTypePkgName = leaf.Pkg
		goType = leaf.Name
	}
	targetPkgName := pkgName
	if goTypePkgName != "" {
		targetPkgName = goTypePkgName
	}
	pkg, exist := meta.Packages[targetPkgName]
	if !exist {
		return nil
	}
	var out []enumDocEntry
	for _, file := range pkg.Files {
		for _, variable := range file.Variables {
			if getStringFromPool(meta, variable.Tok) != "const" {
				continue
			}
			varType := variableTypeString(variable, meta)
			resolvedType := getStringFromPool(meta, variable.ResolvedType)
			targetType := varType
			if targetType == "" {
				targetType = resolvedType
			}
			if !typeMatches(targetType, goType, meta) &&
				!(varType == "" && isInSameGroupAsTypedConstant(variable.GroupIndex, goType, file.Variables, meta)) {
				continue
			}
			comment := strings.TrimSpace(getStringFromPool(meta, variable.Comments))
			if comment == "" {
				continue
			}
			vals := extractEnumValues([]EnumConstant{{
				Name:     getStringFromPool(meta, variable.Name),
				Type:     varType,
				Resolved: resolvedType,
				Value:    variable.ComputedValue,
				Group:    variable.GroupIndex,
			}})
			if len(vals) == 0 {
				continue
			}
			out = append(out, enumDocEntry{
				Value:   vals[0],
				Comment: strings.Join(strings.Fields(comment), " "),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return fmt.Sprintf("%v", out[i].Value) < fmt.Sprintf("%v", out[j].Value)
	})
	return out
}

// extractStructTagValue reads a Go struct tag value using reflect.StructTag,
// falling back to simple string extraction for synthetic test tag strings.
func extractStructTagValue(rawTag, key string) string {
	if rawTag == "" {
		return ""
	}
	if v := reflect.StructTag(rawTag).Get(key); v != "" {
		return v
	}
	prefix := key + ":"
	idx := strings.Index(rawTag, prefix)
	if idx < 0 {
		return ""
	}
	rest := rawTag[idx+len(prefix):]
	if strings.HasPrefix(rest, `"`) {
		rest = rest[1:]
		if end := strings.IndexByte(rest, '"'); end >= 0 {
			return rest[:end]
		}
		return rest
	}
	if end := strings.IndexByte(rest, ' '); end >= 0 {
		return rest[:end]
	}
	return rest
}
