package usage

import (
	"encoding/json"
	"math"
)

// 金额与价格一律使用整数微美元（1e-6 USD），避免 float64 累加误差。
// 价格单位是「每 100 万 token 的微美元数」，因此 1M token 单价 2.5 USD
// 表示为 2_500_000。
const (
	// PerMillionTokens 是价格表引用的 token 计量单位。
	PerMillionTokens = 1_000_000
	// MicroPerUSD 是一美元包含的微美元数量。
	MicroPerUSD = 1_000_000
)

// ModelPricing 是单个模型的多维价格条目。所有价格字段都是整数微美元/1M token；
// cache 与 image/audio 等维度缺省时回退到 input/output 价格与内置比例。
type ModelPricing struct {
	Model string `json:"model"`

	InputMicroPer1M  int64 `json:"input_micro_per_1m"`
	OutputMicroPer1M int64 `json:"output_micro_per_1m"`

	CacheReadMicroPer1M    int64 `json:"cache_read_micro_per_1m,omitempty"`
	CacheWrite5mMicroPer1M int64 `json:"cache_write_5m_micro_per_1m,omitempty"`
	CacheWrite1hMicroPer1M int64 `json:"cache_write_1h_micro_per_1m,omitempty"`

	ImageMicroPer1M     int64 `json:"image_micro_per_1m,omitempty"`
	AudioMicroPer1M     int64 `json:"audio_micro_per_1m,omitempty"`
	ReasoningMicroPer1M int64 `json:"reasoning_micro_per_1m,omitempty"`

	// RequestFixedMicro 是每请求固定费（微美元），与 token 数无关。
	RequestFixedMicro int64 `json:"request_fixed_micro,omitempty"`
}

// pricingWire 兼容两代持久化格式：旧格式只有 input/output 的美元单价，
// 新格式读写微单位字段。反序列化时统一归一到微单位，避免旧文件丢失价格。
type pricingWire struct {
	Model string `json:"model"`

	InputPricePer1M  *float64 `json:"input_price_per_1m"`
	OutputPricePer1M *float64 `json:"output_price_per_1m"`

	InputMicroPer1M  *int64 `json:"input_micro_per_1m"`
	OutputMicroPer1M *int64 `json:"output_micro_per_1m"`

	CacheReadMicroPer1M    *int64 `json:"cache_read_micro_per_1m"`
	CacheWrite5mMicroPer1M *int64 `json:"cache_write_5m_micro_per_1m"`
	CacheWrite1hMicroPer1M *int64 `json:"cache_write_1h_micro_per_1m"`

	ImageMicroPer1M     *int64 `json:"image_micro_per_1m"`
	AudioMicroPer1M     *int64 `json:"audio_micro_per_1m"`
	ReasoningMicroPer1M *int64 `json:"reasoning_micro_per_1m"`

	RequestFixedMicro *int64 `json:"request_fixed_micro"`
}

// UnmarshalJSON 兼容旧版美元单价：当微单位字段缺失时按当前汇率换算。
func (p *ModelPricing) UnmarshalJSON(data []byte) error {
	var w pricingWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*p = ModelPricing{Model: w.Model}
	p.InputMicroPer1M = pickMicro(w.InputMicroPer1M, w.InputPricePer1M)
	p.OutputMicroPer1M = pickMicro(w.OutputMicroPer1M, w.OutputPricePer1M)
	p.CacheReadMicroPer1M = pickOptionalMicro(w.CacheReadMicroPer1M)
	p.CacheWrite5mMicroPer1M = pickOptionalMicro(w.CacheWrite5mMicroPer1M)
	p.CacheWrite1hMicroPer1M = pickOptionalMicro(w.CacheWrite1hMicroPer1M)
	p.ImageMicroPer1M = pickOptionalMicro(w.ImageMicroPer1M)
	p.AudioMicroPer1M = pickOptionalMicro(w.AudioMicroPer1M)
	p.ReasoningMicroPer1M = pickOptionalMicro(w.ReasoningMicroPer1M)
	p.RequestFixedMicro = pickOptionalMicro(w.RequestFixedMicro)
	return nil
}

func pickMicro(micro *int64, usd *float64) int64 {
	if micro != nil {
		return clampMicro(*micro)
	}
	if usd != nil {
		return USDToMicro(*usd)
	}
	return 0
}

func pickOptionalMicro(micro *int64) int64 {
	if micro == nil {
		return 0
	}
	return clampMicro(*micro)
}

func clampMicro(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

// USDToMicro 把美元单价换算为整数微单位（四舍五入）。
func USDToMicro(usd float64) int64 {
	if usd <= 0 {
		return 0
	}
	return int64(math.Round(usd * MicroPerUSD))
}

// MicroToUSD 把整数微单位换算为美元，仅用于展示。
func MicroToUSD(micro int64) float64 {
	return float64(micro) / MicroPerUSD
}

// USDPricing 构造一个只含输入/输出单价的条目，保留旧价格表的可读写法。
func USDPricing(model string, inputUSDPer1M, outputUSDPer1M float64) ModelPricing {
	return ModelPricing{
		Model:            model,
		InputMicroPer1M:  USDToMicro(inputUSDPer1M),
		OutputMicroPer1M: USDToMicro(outputUSDPer1M),
	}
}

// InputPriceUSDPer1M 返回用于展示与路由的输入单价（美元/1M token）。
func (p ModelPricing) InputPriceUSDPer1M() float64 {
	return MicroToUSD(p.InputMicroPer1M)
}

// OutputPriceUSDPer1M 返回用于展示与路由的输出单价（美元/1M token）。
func (p ModelPricing) OutputPriceUSDPer1M() float64 {
	return MicroToUSD(p.OutputMicroPer1M)
}

// cacheReadRateMicro 返回 cache 读单价；缺省时按输入的固定折扣回退。
func (p ModelPricing) cacheReadRateMicro() int64 {
	if p.CacheReadMicroPer1M > 0 {
		return p.CacheReadMicroPer1M
	}
	return int64(math.Round(float64(p.InputMicroPer1M) * cacheReadPriceRatio))
}

// cacheWrite5mRateMicro 返回 5 分钟 TTL 的 cache 写单价；缺省时按输入的固定溢价回退。
func (p ModelPricing) cacheWrite5mRateMicro() int64 {
	if p.CacheWrite5mMicroPer1M > 0 {
		return p.CacheWrite5mMicroPer1M
	}
	return int64(math.Round(float64(p.InputMicroPer1M) * cacheWritePriceRatio))
}

// cacheWrite1hRateMicro 返回 1 小时 TTL 的 cache 写单价；缺省时回退到 5 分钟档。
func (p ModelPricing) cacheWrite1hRateMicro() int64 {
	if p.CacheWrite1hMicroPer1M > 0 {
		return p.CacheWrite1hMicroPer1M
	}
	return p.cacheWrite5mRateMicro()
}

func (p ModelPricing) reasoningRateMicro() int64 {
	if p.ReasoningMicroPer1M > 0 {
		return p.ReasoningMicroPer1M
	}
	return p.OutputMicroPer1M
}

// priceMicro 计算 tokens 个 token 在 microPer1M 单价下的微美元成本（四舍五入）。
// tokens 上限约为 1e10、单价上限约为 1e9，乘积仍在 int64 范围内。
func priceMicro(tokens, microPer1M int64) int64 {
	if tokens <= 0 || microPer1M <= 0 {
		return 0
	}
	return (tokens*microPer1M + PerMillionTokens/2) / PerMillionTokens
}

// EstimateCostMicro 用当前价格表估算一次请求成本（微美元）。
// 供响应缓存统计节省金额使用，不写用量记录。
func EstimateCostMicro(model string, inputTokens, outputTokens int64) int64 {
	p := fallbackPricing(model)
	if lp, ok := LookupPricing(model); ok {
		p = lp
	}
	return estimateCostMicro(UsageDetail{InputTokens: inputTokens, OutputTokens: outputTokens}, p)
}

// estimateCostMicro 按 token 明细逐项计价，返回微美元整数成本。
// v2 明细缺失时退化为粗粒度 input/output 全价，与旧行为保持一致。
func estimateCostMicro(d UsageDetail, p ModelPricing) int64 {
	var cost int64

	inputTotal := d.UncachedInputTokens + d.CacheReadTokens + d.CacheWriteTokens
	if inputTotal > 0 {
		cost += priceMicro(d.UncachedInputTokens, p.InputMicroPer1M)
		cost += priceMicro(d.CacheReadTokens, p.cacheReadRateMicro())
		if d.CacheWrite5mTokens > 0 || d.CacheWrite1hTokens > 0 {
			cost += priceMicro(d.CacheWrite5mTokens, p.cacheWrite5mRateMicro())
			cost += priceMicro(d.CacheWrite1hTokens, p.cacheWrite1hRateMicro())
		} else {
			cost += priceMicro(d.CacheWriteTokens, p.cacheWrite5mRateMicro())
		}
		// 图片/音频 token 仅在其作为独立维度上报时计价，避免与 input 重复计费。
		cost += priceMicro(d.ImageTokens, p.ImageMicroPer1M)
		cost += priceMicro(d.AudioTokens, p.AudioMicroPer1M)
	} else {
		cost += priceMicro(d.InputTokens, p.InputMicroPer1M)
	}

	outputTotal := d.NonReasoningOutput + d.ReasoningTokens
	if outputTotal > 0 {
		cost += priceMicro(d.NonReasoningOutput, p.OutputMicroPer1M)
		cost += priceMicro(d.ReasoningTokens, p.reasoningRateMicro())
	} else {
		cost += priceMicro(d.OutputTokens, p.OutputMicroPer1M)
	}

	// 未分类 token 此前完全免费，按（更低的）输入价计费，避免静默漏计。
	cost += priceMicro(d.UnclassifiedTokens, p.InputMicroPer1M)

	cost += p.RequestFixedMicro
	return cost
}
