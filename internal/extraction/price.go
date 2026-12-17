package extraction

// price is what a model costs in millionths of a dollar per million tokens.
type price struct{ input, output int64 }

// listPrices is the standard paid tier of https://ai.google.dev/gemini-api/docs/pricing, as
// read on 2026-12-17. Thinking is billed as output. A model that is not listed here cannot
// be used, because its spending could not be limited.
var listPrices = map[string]price{
	"gemini-3.5-flash-lite": {input: 300_000, output: 2_500_000},
	"gemini-3.1-flash-lite": {input: 250_000, output: 1_500_000},
}

// cost is in millionths of a dollar, rounded up.
func (p price) cost(inputTokens, outputTokens int) int64 {
	const perTokens = 1_000_000
	return (int64(inputTokens)*p.input + int64(outputTokens)*p.output + perTokens - 1) / perTokens
}

// worstCase is the most that reading the report can cost. Every token stands for at least
// one byte, so the request cannot hold more tokens than bytes.
func (p price) worstCase(report string) int64 {
	return p.cost(len(requestBody(report)), maxOutputTokens)
}
