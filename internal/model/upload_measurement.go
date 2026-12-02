package model

// UploadMeasurement is receiver accounting shared by the link test and CF entry
// optimizer. Bytes includes partial requests received within the NAS's 10s window.
type UploadMeasurement struct {
	ID        string `json:"id"`
	Bytes     int64  `json:"bytes"`
	ElapsedMS int64  `json:"elapsedMs"`
	Complete  bool   `json:"complete"`
	Error     string `json:"error,omitempty"`
}
