package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type CLIConfig struct {
	Command         string            `yaml:"command"`
	ArgsTemplate    string            `yaml:"args_template"`
	PromptArg       string            `yaml:"prompt_arg"`
	PromptSeparator string            `yaml:"prompt_separator"`
	PromptPosition  string            `yaml:"prompt_position"` // "flag" or "tail"
	Workdir         string            `yaml:"workdir"`
	Env             map[string]string `yaml:"env"`
	Timeout         int               `yaml:"timeout"` // 秒, 0 表示不超时
}

type StreamConfig struct {
	Supported bool   `yaml:"supported"`
	Format    string `yaml:"format"` // "plain" or "line"
}

type TokenEstimateConfig struct {
	Method string  `yaml:"method"`
	Ratio  float64 `yaml:"ratio"`
}

type ModelConfig struct {
	Name          string              `yaml:"name"`
	Description   string              `yaml:"description"`
	CLI           CLIConfig           `yaml:"cli"`
	Stream        StreamConfig        `yaml:"stream"`
	TokenEstimate TokenEstimateConfig `yaml:"token_estimate"`
}

type ServerConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

type DefaultsConfig struct {
	Model          string `yaml:"model"`
	APIKey         string `yaml:"api_key"`
	MaxConcurrency int    `yaml:"max_concurrency"`
}

type AppConfig struct {
	Server   ServerConfig   `yaml:"server"`
	Defaults DefaultsConfig `yaml:"defaults"`
	Models   []ModelConfig  `yaml:"models"`
}

// modelMap 缓存，通过方法访问
func (c *AppConfig) GetModel(name string) *ModelConfig {
	for i := range c.Models {
		if c.Models[i].Name == name {
			return &c.Models[i]
		}
	}
	return nil
}

func (c *AppConfig) GetDefaultModel() *ModelConfig {
	return c.GetModel(c.Defaults.Model)
}

func Load(path string) (*AppConfig, error) {
	if path == "" {
		return nil, fmt.Errorf("配置文件路径不能为空")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}

	cfg := &AppConfig{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}

	return cfg, nil
}
