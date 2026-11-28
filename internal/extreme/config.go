package extreme

import (
	"fmt"
	"math"
	"time"
)

type Config struct {
	Enabled      bool          `json:"enabled" yaml:"enabled"`
	NotifyWechat bool          `json:"notify_wechat" yaml:"notify_wechat"`
	WebhookID    string        `json:"webhook_id" yaml:"webhook_id"`
	Threshold5m  float64       `json:"threshold_5m" yaml:"threshold_5m"`
	Threshold1h  float64       `json:"threshold_1h" yaml:"threshold_1h"`
	Threshold4h  float64       `json:"threshold_4h" yaml:"threshold_4h"`
	Threshold24h float64       `json:"threshold_24h" yaml:"threshold_24h"`
	Cooldown     time.Duration `json:"cooldown" yaml:"cooldown"`
}

func DefaultConfig() Config {
	return Config{
		Enabled:      true,
		NotifyWechat: true,
		Threshold5m:  10.0,
		Threshold1h:  20.0,
		Threshold4h:  30.0,
		Threshold24h: 50.0,
		Cooldown:     4 * time.Hour,
	}
}

func (c *Config) Validate() error {
	if math.IsNaN(c.Threshold5m) || math.IsInf(c.Threshold5m, 0) || c.Threshold5m <= 0 || c.Threshold5m > 500 {
		return fmt.Errorf("5分钟阈值需在 0%% 至 500%% 之间")
	}
	if math.IsNaN(c.Threshold1h) || math.IsInf(c.Threshold1h, 0) || c.Threshold1h <= 0 || c.Threshold1h > 1000 {
		return fmt.Errorf("1小时阈值需在 0%% 至 1000%% 之间")
	}
	if math.IsNaN(c.Threshold4h) || math.IsInf(c.Threshold4h, 0) || c.Threshold4h <= 0 || c.Threshold4h > 2000 {
		return fmt.Errorf("4小时阈值需在 0%% 至 2000%% 之间")
	}
	if math.IsNaN(c.Threshold24h) || math.IsInf(c.Threshold24h, 0) || c.Threshold24h <= 0 || c.Threshold24h > 5000 {
		return fmt.Errorf("24小时阈值需在 0%% 至 5000%% 之间")
	}
	if c.Cooldown <= 0 || c.Cooldown > 30*24*time.Hour {
		return fmt.Errorf("冷却时间需大于 0 且不超过 30 天")
	}
	return nil
}
