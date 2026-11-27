package mcp

import (
	"context"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func handleShortenAndShare(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	url := req.Params.Arguments["url"]
	platform := req.Params.Arguments["platform"]
	if platform == "" {
		platform = "general"
	}
	text := fmt.Sprintf(
		"Сократи следующий URL и подготовь результат для публикации в %s.\nURL: %s",
		platform, url,
	)
	return &sdkmcp.GetPromptResult{
		Description: "Сократить URL и подготовить текст для публикации",
		Messages: []*sdkmcp.PromptMessage{
			{Role: "user", Content: &sdkmcp.TextContent{Text: text}},
		},
	}, nil
}

func handleBatchShorten(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	urls := req.Params.Arguments["urls"]
	text := fmt.Sprintf(
		"Сократи каждый из этих URL и верни таблицу с исходными и короткими версиями:\n%s",
		urls,
	)
	return &sdkmcp.GetPromptResult{
		Description: "Пакетно сократить несколько URL и вернуть таблицу",
		Messages: []*sdkmcp.PromptMessage{
			{Role: "user", Content: &sdkmcp.TextContent{Text: text}},
		},
	}, nil
}
