package api

// SplitResponse is returned by GET /split.
type SplitResponse struct {
	Chunks    []string `json:"chunks"`
	Sizes     []int    `json:"sizes"`
	ReadMs    float64  `json:"read_ms"`
	ComputeMs float64  `json:"compute_ms"`
	WriteMs   float64  `json:"write_ms"`
}

// MapResponse is returned by GET /map.
type MapResponse struct {
	Output    string  `json:"output"`
	Bytes     int     `json:"bytes"`
	Words     int     `json:"words"`
	Distinct  int     `json:"distinct"`
	ReadMs    float64 `json:"read_ms"`
	ComputeMs float64 `json:"compute_ms"`
	WriteMs   float64 `json:"write_ms"`
}

// ReduceResponse is returned by GET /reduce.
type ReduceResponse struct {
	Output    string  `json:"output"`
	Inputs    int     `json:"inputs"`
	Words     int     `json:"words"`
	Distinct  int     `json:"distinct"`
	ReadMs    float64 `json:"read_ms"`
	ComputeMs float64 `json:"compute_ms"`
	WriteMs   float64 `json:"write_ms"`
}