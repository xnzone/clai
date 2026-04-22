package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"clai/internal/config"
)

// BuildCommand 根据 CLIConfig 和 prompt 构建完整命令字符串
func BuildCommand(cli config.CLIConfig, prompt string) string {
	var sb strings.Builder
	sb.WriteString(cli.Command)

	// 固定参数模板
	if cli.ArgsTemplate != "" {
		sb.WriteString(" ")
		sb.WriteString(cli.ArgsTemplate)
	}

	// 添加 prompt
	if cli.PromptPosition == "tail" {
		sb.WriteString(" ")
		sb.WriteString(shellQuote(prompt))
	} else {
		sb.WriteString(" ")
		sb.WriteString(cli.PromptArg)
		sb.WriteString(" ")
		sb.WriteString(shellQuote(prompt))
	}

	return sb.String()
}

// shellQuote 给字符串加单引号，并转义内部的单引号
func shellQuote(s string) string {
	// 如果不含单引号和特殊字符，直接返回
	if !strings.ContainsAny(s, `' " \t\n$%!#|&;<>(){}[]?*~`) {
		return s
	}
	// 用单引号包裹，内部单引号用 '\'' 转义
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// buildEnv 构建环境变量
func buildEnv(cli config.CLIConfig) []string {
	if len(cli.Env) == 0 {
		return nil
	}
	env := os.Environ()
	for k, v := range cli.Env {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	return env
}

// RunStream 流式执行 CLI 命令，通过 channel 逐块输出
func RunStream(ctx context.Context, model *config.ModelConfig, prompt string) (<-chan string, <-chan error) {
	outCh := make(chan string, 64)
	errCh := make(chan error, 1)

	go func() {
		defer close(outCh)
		defer close(errCh)

		cmdStr := BuildCommand(model.CLI, prompt)
		cmd := exec.CommandContext(ctx, "sh", "-c", cmdStr)

		if model.CLI.Workdir != "" {
			cmd.Dir = model.CLI.Workdir
		}
		if env := buildEnv(model.CLI); env != nil {
			cmd.Env = env
		}

		// 获取 stdout pipe
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			errCh <- fmt.Errorf("创建 stdout pipe 失败: %w", err)
			return
		}
		var stderrBuf strings.Builder
		cmd.Stderr = &stderrBuf

		if err := cmd.Start(); err != nil {
			errCh <- fmt.Errorf("启动命令失败: %w", err)
			return
		}

		// 逐行读取 stdout
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		for scanner.Scan() {
			line := scanner.Text()
			outCh <- line + "\n"
		}

		if err := cmd.Wait(); err != nil {
			stderr := stderrBuf.String()
			errCh <- fmt.Errorf("命令执行失败: %w, stderr: %s", err, stderr)
			return
		}

		errCh <- nil
	}()

	return outCh, errCh
}

// RunFull 非流式执行 CLI 命令，返回完整输出
func RunFull(ctx context.Context, model *config.ModelConfig, prompt string) (string, error) {
	timeout := time.Duration(model.CLI.Timeout) * time.Second
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	cmdStr := BuildCommand(model.CLI, prompt)
	cmd := exec.CommandContext(ctx, "sh", "-c", cmdStr)

	if model.CLI.Workdir != "" {
		cmd.Dir = model.CLI.Workdir
	}
	if env := buildEnv(model.CLI); env != nil {
		cmd.Env = env
	}

	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("命令执行失败: %w, stderr: %s", err, stderr.String())
	}

	return stdout.String(), nil
}
