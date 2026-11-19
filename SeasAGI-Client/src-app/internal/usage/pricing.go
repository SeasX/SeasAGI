package usage

import (
	"encoding/json"
	"math"
)

// Amounts and prices always use integer micro-USD (1e-6 USD) to avoid float64
// accumulation errors. Prices are expressed as "micro-USD per 1M tokens", so a
// unit price of 2.5 USD per 1M tokens is represented as 2_500_000.
const (
	// PerMillionTokens is the token unit referenced by the pricing table.
	PerMillionTokens = 1_000_000
	// MicroPerUSD is the number of micro-USD in one dollar.
	MicroPerUSD = 1_000_000
)

// ModelPricing is the multi-dimensional price entry for a single model. All
// price fields are integer micro-USD per 1M tokens; when cache and image/audio
// dimensions are absent they fall back to the input/output price and built-in
// ratios.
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

	// RequestFixedMicro is the fixed per-request fee (micro-USD), independent of
	// the token count.
	RequestFixedMicro int64 `json:"request_fixed_micro,omitempty"`
}

// pricingWire is compatible with two generations of persistence format: the old
// format only has input/output USD unit prices, while the new format reads and
// writes micro-unit fields. On unmarshal both are normalized to micro units so
// old files do not lose their prices.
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

// UnmarshalJSON is compatible with legacy USD unit prices: when the micro-unit
// fields are missing they are converted at the current rate.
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

// USDToMicro converts a USD unit price to integer micro units (rounded).
func USDToMicro(usd float64) int64 {
	if usd <= 0 {
		return 0
	}
	return int64(math.Round(usd * MicroPerUSD))
}

// MicroToUSD converts integer micro units to USD; used for display only.
func MicroToUSD(micro int64) float64 {
	return float64(micro) / MicroPerUSD
}

// USDPricing builds an entry with only input/output unit prices, preserving the
// readable style of the legacy pricing table.
func USDPricing(model string, inputUSDPer1M, outputUSDPer1M float64) ModelPricing {
	return ModelPricing{
		Model:            model,
		InputMicroPer1M:  USDToMicro(inputUSDPer1M),
		OutputMicroPer1M: USDToMicro(outputUSDPer1M),
	}
}

// InputPriceUSDPer1M returns the input unit price (USD per 1M tokens) used for
// display and routing.
func (p ModelPricing) InputPriceUSDPer1M() float64 {
	return MicroToUSD(p.InputMicroPer1M)
}

// OutputPriceUSDPer1M returns the output unit price (USD per 1M tokens) used for
// display and routing.
func (p ModelPricing) OutputPriceUSDPer1M() float64 {
	return MicroToUSD(p.OutputMicroPer1M)
}

// cacheReadRateMicro returns the cache read unit price; when absent it falls
// back to a fixed discount on the input price.
func (p ModelPricing) cacheReadRateMicro() int64 {
	if p.CacheReadMicroPer1M > 0 {
		return p.CacheReadMicroPer1M
	}
	return int64(math.Round(float64(p.InputMicroPer1M) * cacheReadPriceRatio))
}

// cacheWrite5mRateMicro returns the cache write unit price for the 5-minute TTL;
// when absent it falls back to a fixed premium on the input price.
func (p ModelPricing) cacheWrite5mRateMicro() int64 {
	if p.CacheWrite5mMicroPer1M > 0 {
		return p.CacheWrite5mMicroPer1M
	}
	return int64(math.Round(float64(p.InputMicroPer1M) * cacheWritePriceRatio))
}

// cacheWrite1hRateMicro returns the cache write unit price for the 1-hour TTL;
// when absent it falls back to the 5-minute rate.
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

// priceMicro computes the micro-USD cost of the given number of tokens at the
// microPer1M unit price (rounded). The token count is capped around 1e10 and the
// unit price around 1e9, so the product stays within int64 range.
func priceMicro(tokens, microPer1M int64) int64 {
	if tokens <= 0 || microPer1M <= 0 {
		return 0
	}
	return (tokens*microPer1M + PerMillionTokens/2) / PerMillionTokens
}

// EstimateCostMicro estimates the cost of a single request (micro-USD) using the
// current pricing table. Used for response-cache savings stats; does not write a
// usage record.
func EstimateCostMicro(model string, inputTokens, outputTokens int64) int64 {
	p := fallbackPricing(model)
	if lp, ok := LookupPricing(model); ok {
		p = lp
	}
	return estimateCostMicro(UsageDetail{InputTokens: inputTokens, OutputTokens: outputTokens}, p)
}

// estimateCostMicro prices each token breakdown item and returns the integer
// micro-USD cost. When v2 details are missing it degrades to coarse-grained
// input/output full prices, matching the legacy behavior.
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
		// Image/audio tokens are priced only when reported as a separate dimension,
		// to avoid double-billing against input.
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

	// Unclassified tokens were previously free; bill them at the (lower) input
	// price to avoid silently undercounting.
	cost += priceMicro(d.UnclassifiedTokens, p.InputMicroPer1M)

	cost += p.RequestFixedMicro
	return cost
}
