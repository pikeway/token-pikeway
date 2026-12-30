package ops

// pikeway_output_tps.go defines nullable exact percentiles of individual
// completed streaming attempts, distinct from aggregate token throughput.

type PikewayOutputTPS struct {
	Status  string   `json:"status"`
	Samples *int64   `json:"samples"`
	P5      *float64 `json:"p5"`
	P10     *float64 `json:"p10"`
	P50     *float64 `json:"p50"`
}

type PikewayOutputTPSFields struct {
	OutputTPS *PikewayOutputTPS `json:"output_tps"`
}
