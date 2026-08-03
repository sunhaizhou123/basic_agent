package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// WeatherParams 天气查询参数
type WeatherParams struct {
	City string `json:"city" jsonschema:"description=查询天气的城市"`
}

// wttr.in API 响应结构体
type wttrResponse struct {
	CurrentCondition []wttrCurrentCondition `json:"current_condition"`
}

type wttrCurrentCondition struct {
	TempC          string     `json:"temp_C"`
	FeelsLikeC     string     `json:"FeelsLikeC"`
	Humidity       string     `json:"humidity"`
	WindSpeedKmph  string     `json:"windspeedKmph"`
	WindDir16Point string     `json:"winddir16Point"`
	WeatherDesc    []wttrDesc `json:"weatherDesc"`
}

type wttrDesc struct {
	Value string `json:"value"`
}

// WeatherTool 查询指定城市的天气（使用 wttr.in 免费 API）
func WeatherTool(ctx context.Context, p WeatherParams) (string, error) {
	if p.City == "" {
		return "请提供城市名称", nil
	}

	escaped := url.PathEscape(p.City)
	apiURL := fmt.Sprintf("https://wttr.in/%s?format=j1", escaped)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return fmt.Sprintf("%s: 天气查询失败 - %s", p.City, err.Error()), nil
	}
	req.Header.Set("User-Agent", "basic-agent-weather/1.0")
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Sprintf("%s: 天气查询失败 - %s", p.City, err.Error()), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("%s: 天气查询失败 - HTTP %d", p.City, resp.StatusCode), nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return fmt.Sprintf("%s: 天气查询失败 - %s", p.City, err.Error()), nil
	}

	var result wttrResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Sprintf("%s: 天气数据解析失败", p.City), nil
	}

	if len(result.CurrentCondition) == 0 {
		return fmt.Sprintf("%s: 未获取到天气数据", p.City), nil
	}

	c := result.CurrentCondition[0]
	desc := ""
	if len(c.WeatherDesc) > 0 {
		desc = c.WeatherDesc[0].Value
	}

	return fmt.Sprintf("%s: %s, 温度 %s°C (体感 %s°C), 湿度 %s%%, 风速 %skm/h (%s)",
		p.City, desc, c.TempC, c.FeelsLikeC, c.Humidity, c.WindSpeedKmph, c.WindDir16Point), nil
}
