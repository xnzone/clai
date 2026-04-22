package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"clai/internal/cli"
	"clai/internal/config"
	"clai/internal/openai"

	"github.com/gin-gonic/gin"
)

type Server struct {
	cfg *config.AppConfig
}

func New(cfg *config.AppConfig) *Server {
	return &Server{cfg: cfg}
}

func (s *Server) Run() error {
	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()

	// API 路由
	v1 := r.Group("/v1")
	{
		v1.POST("/chat/completions", s.chatCompletions)
		v1.GET("/models", s.listModels)
		v1.GET("/models/:model", s.getModel)
	}

	r.GET("/health", s.health)

	addr := fmt.Sprintf("%s:%d", s.cfg.Server.Host, s.cfg.Server.Port)
	log.Printf("🚀 clai 服务启动在 http://%s", addr)
	log.Printf("📋 可用模型: %v", s.modelNames())
	return r.Run(addr)
}

func (s *Server) modelNames() []string {
	names := make([]string, 0, len(s.cfg.Models))
	for _, m := range s.cfg.Models {
		names = append(names, m.Name)
	}
	return names
}

// ============ Chat Completions ============

func (s *Server) chatCompletions(c *gin.Context) {
	// ---- 调试日志：打印请求头 ----
	log.Printf("====== 新请求 ======")
	log.Printf("📡 请求路径: %s %s", c.Request.Method, c.Request.URL.String())
	for k, v := range c.Request.Header {
		log.Printf("📤 Header: %s = %v", k, v)
	}

	// 读取原始请求体用于日志
	bodyBytes, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, openai.ErrorResponse{
			Error: openai.ErrorDetail{Message: fmt.Sprintf("读取请求体失败: %v", err), Type: "invalid_request_error"},
		})
		return
	}
	log.Printf("📥 请求体: %s", string(bodyBytes))

	var req openai.ChatCompletionRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		c.JSON(http.StatusBadRequest, openai.ErrorResponse{
			Error: openai.ErrorDetail{Message: fmt.Sprintf("请求解析失败: %v", err), Type: "invalid_request_error"},
		})
		return
	}

	log.Printf("📋 Model: %s, Stream: %v, Messages数量: %d", req.Model, req.Stream, len(req.Messages))
	for i, msg := range req.Messages {
		content := msg.Content
		if len(content) > 200 {
			content = content[:200] + "..."
		}
		log.Printf("  💬 Message[%d]: role=%s, content=%s", i, msg.Role, content)
	}

	// 查找模型
	modelCfg := s.cfg.GetModel(req.Model)
	if modelCfg == nil {
		// 尝试默认模型
		modelCfg = s.cfg.GetDefaultModel()
		if modelCfg == nil {
			c.JSON(http.StatusBadRequest, openai.ErrorResponse{
				Error: openai.ErrorDetail{Message: fmt.Sprintf("模型不存在: %s", req.Model), Type: "invalid_request_error"},
			})
			return
		}
	}

	// 构造 prompt：将 messages 拼接为文本
	prompt := buildPrompt(req.Messages)

	if req.Stream {
		s.handleStream(c, modelCfg, req.Model, prompt)
	} else {
		s.handleNonStream(c, modelCfg, req.Model, prompt)
	}
}

func (s *Server) handleNonStream(c *gin.Context, modelCfg *config.ModelConfig, modelName, prompt string) {
	ctx := context.Background()
	output, err := cli.RunFull(ctx, modelCfg, prompt)
	if err != nil {
		log.Printf("❌ CLI 执行错误: %v", err)
		c.JSON(http.StatusInternalServerError, openai.ErrorResponse{
			Error: openai.ErrorDetail{Message: err.Error(), Type: "server_error"},
		})
		return
	}

	// 估算 token
	promptTokens := openai.EstimateTokens(prompt, modelCfg.TokenEstimate.Ratio)
	completionTokens := openai.EstimateTokens(output, modelCfg.TokenEstimate.Ratio)

	resp := openai.ChatCompletionResponse{
		ID:      openai.GenerateID(),
		Object:  "chat.completion",
		Created: openai.Now(),
		Model:   modelName,
		Choices: []openai.Choice{
			{
				Index: 0,
				Message: openai.ChoiceMessage{
					Role:    "assistant",
					Content: strings.TrimSpace(output),
				},
				FinishReason: "stop",
			},
		},
		Usage: openai.CompletionUsage{
			PromptTokens:     promptTokens,
			CompletionTokens: completionTokens,
			TotalTokens:      promptTokens + completionTokens,
		},
	}

	c.JSON(http.StatusOK, resp)
}

func (s *Server) handleStream(c *gin.Context, modelCfg *config.ModelConfig, modelName, prompt string) {
	ctx := context.Background()
	outCh, errCh := cli.RunStream(ctx, modelCfg, prompt)

	// 设置 SSE 头
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	chunkID := openai.GenerateID()
	created := openai.Now()
	cw := c.Writer

	// 发送 role delta（第一个 chunk）
	firstChunk := openai.ChatCompletionChunk{
		ID:      chunkID,
		Object:  "chat.completion.chunk",
		Created: created,
		Model:   modelName,
		Choices: []openai.StreamChoice{
			{Index: 0, Delta: openai.DeltaMessage{Role: "assistant", Content: ""}},
		},
	}
	writeSSE(cw, firstChunk)

	// 流式输出内容
	for text := range outCh {
		chunk := openai.ChatCompletionChunk{
			ID:      chunkID,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   modelName,
			Choices: []openai.StreamChoice{
				{Index: 0, Delta: openai.DeltaMessage{Content: text}},
			},
		}
		writeSSE(cw, chunk)
	}

	// 检查错误
	if err := <-errCh; err != nil {
		log.Printf("❌ 流式执行错误: %v", err)
		// 发送错误作为 content
		errChunk := openai.ChatCompletionChunk{
			ID:      chunkID,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   modelName,
			Choices: []openai.StreamChoice{
				{Index: 0, Delta: openai.DeltaMessage{Content: fmt.Sprintf("\n[ERROR] %v", err)}},
			},
		}
		writeSSE(cw, errChunk)
	}

	// 发送结束标记
	doneChunk := openai.ChatCompletionChunk{
		ID:      chunkID,
		Object:  "chat.completion.chunk",
		Created: created,
		Model:   modelName,
		Choices: []openai.StreamChoice{
			{Index: 0, Delta: openai.DeltaMessage{}, FinishReason: openai.StrPtr("stop")},
		},
	}
	writeSSE(cw, doneChunk)

	// [DONE]
	fmt.Fprintf(cw, "data: [DONE]\n\n")
	cw.(http.Flusher).Flush()
}

func writeSSE(w http.ResponseWriter, v interface{}) {
	data, _ := json.Marshal(v)
	fmt.Fprintf(w, "data: %s\n\n", data)
	w.(http.Flusher).Flush()
}

// ============ Models ============

func (s *Server) listModels(c *gin.Context) {
	models := make([]openai.ModelObject, 0, len(s.cfg.Models))
	for _, m := range s.cfg.Models {
		models = append(models, openai.ModelObject{
			ID:      m.Name,
			Object:  "model",
			Created: openai.Now(),
			OwnedBy: "clai",
		})
	}
	c.JSON(http.StatusOK, openai.ModelListResponse{
		Object: "list",
		Data:   models,
	})
}

func (s *Server) getModel(c *gin.Context) {
	name := c.Param("model")
	m := s.cfg.GetModel(name)
	if m == nil {
		c.JSON(http.StatusNotFound, openai.ErrorResponse{
			Error: openai.ErrorDetail{Message: fmt.Sprintf("模型不存在: %s", name), Type: "not_found"},
		})
		return
	}
	c.JSON(http.StatusOK, openai.ModelObject{
		ID:      m.Name,
		Object:  "model",
		Created: openai.Now(),
		OwnedBy: "clai",
	})
}

// ============ Health ============

func (s *Server) health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok", "time": time.Now().Format(time.RFC3339)})
}

// ============ 辅助函数 ============

// buildPrompt 将 OpenAI messages 格式拼接为 CLI 用的 prompt 文本
func buildPrompt(messages []openai.ChatMessage) string {
	var sb strings.Builder
	for i, msg := range messages {
		switch msg.Role {
		case "system":
			sb.WriteString(fmt.Sprintf("[System] %s\n", msg.Content))
		case "user":
			sb.WriteString(msg.Content)
			if i < len(messages)-1 {
				sb.WriteString("\n")
			}
		case "assistant":
			sb.WriteString(fmt.Sprintf("\n[Assistant] %s\n", msg.Content))
		default:
			sb.WriteString(msg.Content)
			if i < len(messages)-1 {
				sb.WriteString("\n")
			}
		}
	}
	return sb.String()
}
