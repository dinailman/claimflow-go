// Package evals embeds the scored cases and the recorded model responses, so that the
// service can show them in the public demo without reading files at run time.
package evals

import "embed"

// FS holds scored.json and the recordings directory, exactly as the eval commands use them.
// Nothing here is changed for the demo: a recording is only valid for the report, prompt,
// schema and model it was made with.
//
//go:embed scored.json recordings/*.json
var FS embed.FS
