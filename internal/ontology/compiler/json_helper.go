package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/chat"
)

var (
	thinkBlockPattern = regexp.MustCompile(`(?is)<think>.*?</think>`)
	codeFencePattern  = regexp.MustCompile("(?is)```(?:json)?\\s*([\\s\\S]*?)```")
)

// ExtractJSON 从模型响应中容错提取规范化 JSON 字符串：
// 剥离 <think> 思考块、解析 Markdown 代码块、定位首对平衡的花括号/方括号，并清理对象/数组尾随逗号。
func ExtractJSON(raw string) (string, error) {
	cleaned := thinkBlockPattern.ReplaceAllString(raw, "")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", errors.New("empty LLM response")
	}

	if matches := codeFencePattern.FindAllStringSubmatch(cleaned, -1); len(matches) > 0 {
		for _, m := range matches {
			if len(m) > 1 {
				if candidate, err := extractBalancedJSON(m[1]); err == nil {
					return removeTrailingCommas(candidate), nil
				}
			}
		}
	}

	candidate, err := extractBalancedJSON(cleaned)
	if err != nil {
		return "", err
	}
	return removeTrailingCommas(candidate), nil
}

// ParseJSON 从模型响应文本中提取并反序列化为目标类型 T。
func ParseJSON[T any](raw string) (*T, error) {
	extracted, err := ExtractJSON(raw)
	if err != nil {
		return nil, err
	}
	var out T
	if err := json.Unmarshal([]byte(extracted), &out); err != nil {
		return nil, fmt.Errorf("unmarshal extracted JSON: %w", err)
	}
	return &out, nil
}

// InvokeJSONWithRetry 在全局信号量控制下调用对话模型并解析 JSON，对格式解析错误执行有限次重试修复。
func InvokeJSONWithRetry[T any](
	ctx context.Context,
	llm chat.Chat,
	sem chan struct{},
	messages []chat.Message,
	maxRetries int,
) (*T, error) {
	if llm == nil {
		return nil, errors.New("chat model is nil")
	}
	if maxRetries < 0 {
		maxRetries = 0
	}

	attemptMsgs := make([]chat.Message, len(messages))
	copy(attemptMsgs, messages)

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		respContent, err := callChatWithSem(ctx, llm, sem, attemptMsgs)
		if err != nil {
			return nil, err
		}
		parsed, parseErr := ParseJSON[T](respContent)
		if parseErr == nil {
			return parsed, nil
		}
		lastErr = parseErr
		if attempt == maxRetries {
			break
		}
		attemptMsgs = append(attemptMsgs,
			chat.Message{Role: "assistant", Content: respContent},
			chat.Message{
				Role:    "user",
				Content: fmt.Sprintf("Your previous output was not valid JSON (%v). Return ONLY a valid JSON object matching the requested schema, with no markdown or extra commentary.", parseErr),
			},
		)
	}
	return nil, lastErr
}

var globalLLMSemaphore = make(chan struct{}, DefaultMaxLLMConcurrency)

func callChatWithSem(ctx context.Context, llm chat.Chat, sem chan struct{}, messages []chat.Message) (string, error) {
	if sem != nil && sem != globalLLMSemaphore {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	select {
	case globalLLMSemaphore <- struct{}{}:
		defer func() { <-globalLLMSemaphore }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	resp, err := llm.Chat(ctx, messages, &chat.ChatOptions{
		Temperature: 0.0,
		MaxTokens:   4096,
		Isolated:    true,
	})
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", errors.New("chat model returned nil response")
	}
	return resp.Content, nil
}

func extractBalancedJSON(input string) (string, error) {
	start := -1
	var openChar, closeChar byte
	for i := 0; i < len(input); i++ {
		if input[i] == '{' || input[i] == '[' {
			start = i
			openChar = input[i]
			if openChar == '{' {
				closeChar = '}'
			} else {
				closeChar = ']'
			}
			break
		}
	}
	if start < 0 {
		return "", errors.New("no JSON object or array found in response")
	}

	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(input); i++ {
		ch := input[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			continue
		}
		if ch == openChar {
			depth++
		} else if ch == closeChar {
			depth--
			if depth == 0 {
				return input[start : i+1], nil
			}
		}
	}
	return "", errors.New("unterminated JSON structure in response")
}

func removeTrailingCommas(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inString := false
	escaped := false

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inString {
			b.WriteByte(ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			b.WriteByte(ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(src) && isJSONWhitespace(src[j]) {
				j++
			}
			if j < len(src) && (src[j] == '}' || src[j] == ']') {
				continue
			}
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func isJSONWhitespace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r'
}
