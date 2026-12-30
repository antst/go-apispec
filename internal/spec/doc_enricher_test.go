package spec

import (
	"strings"
	"testing"

	"github.com/antst/go-apispec/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseGoDoc_ChineseAndTags(t *testing.T) {
	raw := `CreateUser 创建新用户账号。

校验用户名长度、邮箱格式并写入数据库，成功后返回 201 及用户信息。

@tag 用户管理, 身份认证
@param id 用户数字 ID
@param keyword 过滤关键字
@throws 400 参数校验失败
@example alice
Deprecated: 请迁移至 v2 接口。`

	parsed := parseGoDoc(raw)
	assert.Equal(t, "CreateUser 创建新用户账号。", parsed.Summary)
	assert.Contains(t, parsed.Description, "校验用户名长度")
	assert.NotContains(t, parsed.Description, "@param")
	assert.NotContains(t, parsed.Description, "@throws")
	assert.NotContains(t, parsed.Description, "Deprecated:")
	assert.True(t, parsed.Deprecated)
	assert.Equal(t, "请迁移至 v2 接口。", parsed.DeprecatedReason)
	assert.Equal(t, []string{"用户管理", "身份认证"}, parsed.RouteTags)
	assert.Equal(t, "用户数字 ID", parsed.Params["id"])
	assert.Equal(t, "过滤关键字", parsed.Params["keyword"])
	assert.Equal(t, "参数校验失败", parsed.Responses["400"])
	assert.Equal(t, "alice", parsed.Example)
}

func TestApplyFieldDocAndTags(t *testing.T) {
	schema := &Schema{Type: "string"}
	applyFieldDocAndTags(schema, "唯一登录用户名。\n@example alice\nDeprecated: 旧字段", `json:"username" default:"guest"`)

	assert.Equal(t, "唯一登录用户名。", schema.Description)
	assert.Equal(t, "alice", schema.Example)
	assert.Equal(t, "guest", schema.Default)
	assert.True(t, schema.Deprecated)

	// Struct tag fallback for example and typed integer conversion.
	intSchema := &Schema{Type: "integer"}
	applyFieldDocAndTags(intSchema, "用户年龄", `json:"age" example:"25" default:"18"`)
	assert.Equal(t, "用户年龄", intSchema.Description)
	assert.Equal(t, int64(25), intSchema.Example)
	assert.Equal(t, int64(18), intSchema.Default)
}

func TestAPISpecTag_DescriptionTitleExample(t *testing.T) {
	parsed := parseAPISpecTag(`json:"code" apispec:"title=验证码,description=6位短信验证码,example=123456"`)
	require.NotNil(t, parsed)
	assert.Equal(t, "验证码", parsed.Title)
	assert.Equal(t, "6位短信验证码", parsed.Description)
	assert.Equal(t, "123456", parsed.Example)

	schema := &Schema{Type: "string"}
	applyAPISpecTag(schema, parsed)
	assert.Equal(t, "验证码", schema.Title)
	assert.Equal(t, "6位短信验证码", schema.Description)
	assert.Equal(t, "123456", schema.Example)
}

func TestExtractValidationConstraints_TrailingTagsAndDiveEmail(t *testing.T) {
	// Trailing example tag must not corrupt max=32.
	c := extractValidationConstraints(`json:"username" validate:"required,min=3,max=32" example:"alice"`)
	require.NotNil(t, c)
	assert.True(t, c.Required)
	require.NotNil(t, c.Min)
	require.NotNil(t, c.Max)
	assert.Equal(t, 3.0, *c.Min)
	assert.Equal(t, 32.0, *c.Max)

	// Gin binding tag supports full rules, not just required.
	b := extractValidationConstraints(`json:"name" binding:"required,min=2,max=20"`)
	require.NotNil(t, b)
	assert.True(t, b.Required)
	require.NotNil(t, b.Min)
	require.NotNil(t, b.Max)
	assert.Equal(t, 2.0, *b.Min)
	assert.Equal(t, 20.0, *b.Max)

	// validate:"dive,email" must not return nil and must set items.format = "email".
	d := extractValidationConstraints(`json:"backup_emails,omitempty" validate:"dive,email"`)
	require.NotNil(t, d)
	assert.True(t, d.Dive)
	assert.Equal(t, "email", d.Format)

	arrSchema := &Schema{Type: "array", Items: &Schema{Type: "string"}}
	applyValidationConstraints(arrSchema, d)
	assert.Equal(t, "email", arrSchema.Items.Format)
}

func TestApplyOperationDocEnrichment(t *testing.T) {
	op := &Operation{
		Parameters: []Parameter{
			{Name: "id", In: "path", Required: true, Schema: &Schema{Type: "string"}},
			{Name: "keyword", In: "query", Schema: &Schema{Type: "string"}},
		},
		Responses: map[string]Response{
			"200": {Description: "OK"},
			"400": {Description: "Bad Request"},
		},
	}

	raw := `查询用户。
@tag Users
@param id 用户唯一 ID
@param keyword 搜索关键字
@throws 400 参数错误
Deprecated: 请迁移至 v2`

	applyOperationDocEnrichment(op, raw)
	assert.True(t, op.Deprecated)
	assert.Equal(t, []string{"Users"}, op.Tags)
	assert.Equal(t, "用户唯一 ID", op.Parameters[0].Description)
	assert.Equal(t, "搜索关键字", op.Parameters[1].Description)
	assert.Equal(t, "参数错误", op.Responses["400"].Description)
}

func TestStructAndFieldCommentsInGenerateStructSchema(t *testing.T) {
	sp := metadata.NewStringPool()
	meta := &metadata.Metadata{
		StringPool: sp,
		Packages:   map[string]*metadata.Package{},
	}

	typ := &metadata.Type{
		Name:     sp.Get("CreateUserReq"),
		Pkg:      sp.Get("demo"),
		Kind:     sp.Get("struct"),
		Comments: sp.Get("CreateUserReq 创建用户请求体。"),
		Fields: []metadata.Field{
			{
				Name:     sp.Get("Username"),
				Type:     sp.Get("string"),
				TypeRef:  metadata.ParseTypeRef("string"),
				Tag:      sp.Get(`json:"username" validate:"required,min=3,max=32" example:"alice"`),
				Scope:    sp.Get(metadata.ScopeExported),
				Comments: sp.Get("唯一登录用户名。"),
			},
		},
	}

	schema, _ := generateStructSchema(map[string]*Schema{}, "demo.CreateUserReq", typ, meta, DefaultAPISpecConfig(), map[string]bool{})
	require.NotNil(t, schema)
	assert.Equal(t, "CreateUserReq 创建用户请求体。", schema.Description)

	uProp := schema.Properties["username"]
	require.NotNil(t, uProp)
	assert.Equal(t, "唯一登录用户名。", uProp.Description)
	assert.Equal(t, "alice", uProp.Example)
	assert.Equal(t, 3, uProp.MinLength)
	assert.Equal(t, 32, uProp.MaxLength)
	assert.True(t, strings.Contains(strings.Join(schema.Required, ","), "username"))
}
