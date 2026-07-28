package tools

import (
	"context"
	"fmt"
)

// WeatherParams 天气查询参数
type WeatherParams struct {
	City string `json:"city" jsonschema:"description=查询天气的城市"`
}

// WeatherTool 查询指定城市的天气
func WeatherTool(_ context.Context, p WeatherParams) (string, error) {
	return fmt.Sprintf("%s: 晴, 25°C, 湿度 45%%", p.City), nil
}
