// Bridge from official API / markdown block objects to v3 block creation args.
// Distinct from operations.go's saveTransactions primitives: this converts an
// external block shape into the v3 create shape rather than building ops.

package v3

import "strings"

// officialToV3Type maps official API block types to v3 types.
var officialToV3Type = map[string]string{
	"paragraph":          "text",
	"heading_1":          "header",
	"heading_2":          "sub_header",
	"heading_3":          "sub_sub_header",
	"bulleted_list_item": "bulleted_list",
	"numbered_list_item": "numbered_list",
	"to_do":              "to_do",
	"toggle":             "toggle",
	"code":               "code",
	"quote":              "quote",
	"callout":            "callout",
	"divider":            "divider",
	"image":              "image",
	"bookmark":           "bookmark",
	"equation":           "equation",
	"embed":              "embed",
	"video":              "video",
	"pdf":                "pdf",
	"audio":              "audio",
	"file":               "file",
}

// BlockArgs is the v3 creation shape derived from an official API block.
type BlockArgs struct {
	Type       string
	Properties map[string]any
	Format     map[string]any
}

// OfficialBlockToV3Args converts an official API block object (as produced by
// the markdown → blocks conversion) into v3 block creation args.
func OfficialBlockToV3Args(block map[string]any) BlockArgs {
	officialType, _ := block["type"].(string)
	v3Type := officialType
	if mapped, ok := officialToV3Type[officialType]; ok {
		v3Type = mapped
	}

	typeData, _ := block[officialType].(map[string]any)
	if typeData == nil {
		return BlockArgs{Type: v3Type}
	}

	properties := map[string]any{}
	format := map[string]any{}

	if richText, ok := typeData["rich_text"].([]any); ok && len(richText) > 0 {
		var text strings.Builder
		for _, rt := range richText {
			if m, ok := rt.(map[string]any); ok {
				if inner, ok := m["text"].(map[string]any); ok {
					if content, ok := inner["content"].(string); ok {
						text.WriteString(content)
					}
				}
			}
		}
		properties["title"] = NewRichText(text.String())
	}

	switch officialType {
	case "code":
		if lang, ok := typeData["language"].(string); ok && lang != "" {
			properties["language"] = NewRichText(lang)
		}
	case "to_do":
		if checked, ok := typeData["checked"].(bool); ok && checked {
			properties["checked"] = NewRichText("Yes")
		}
	case "image", "video", "pdf", "audio", "file", "embed":
		url, _ := typeData["url"].(string)
		if url == "" {
			if external, ok := typeData["external"].(map[string]any); ok {
				url, _ = external["url"].(string)
			}
		}
		if url != "" {
			properties["source"] = NewRichText(url)
		}
	case "bookmark":
		if url, ok := typeData["url"].(string); ok && url != "" {
			properties["link"] = NewRichText(url)
		}
	case "equation":
		if expression, ok := typeData["expression"].(string); ok && expression != "" {
			properties["title"] = NewRichText(expression)
		}
	case "callout":
		if icon, ok := typeData["icon"].(map[string]any); ok {
			if emoji, ok := icon["emoji"].(string); ok && emoji != "" {
				format["page_icon"] = emoji
			}
		}
	}

	args := BlockArgs{Type: v3Type}
	if len(properties) > 0 {
		args.Properties = properties
	}
	if len(format) > 0 {
		args.Format = format
	}
	return args
}
