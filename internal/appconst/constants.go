package appconst

// Pagination defaults shared across handlers.
const (
	DefaultPage     = 1
	DefaultPageSize = 20
	MaxPageSize     = 100
	// MaxPage bounds the page number so (page-1)*pageSize cannot overflow.
	MaxPage = 100000
)

// Confidence thresholds for OCR result classification.
const (
	ConfidenceHigh = 95
	ConfidenceMed  = 80
)

// OCRQuotaDefault is the monthly OCR quota default (calls per month).
const OCRQuotaDefault = 200

// Request body size limits. These are enforced with http.MaxBytesReader
// (see middleware.BodyLimit); MaxMultipartMemory alone is NOT a limit.
const (
	// MaxUploadSize is the maximum size of a single uploaded report file
	// (and of a whole multipart upload request) — 32 MiB.
	MaxUploadSize = 32 << 20
	// MaxJSONSize is the maximum size of an ordinary JSON request body.
	MaxJSONSize = 2 << 20
	// MaxBatchJSONSize is the maximum size of a batch-import confirm body,
	// which carries base64-encoded report files.
	MaxBatchJSONSize = 64 << 20
	// MaxBackupSize is the maximum size of an imported backup archive.
	MaxBackupSize = 512 << 20
)
