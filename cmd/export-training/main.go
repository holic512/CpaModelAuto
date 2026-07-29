/*
@file main.go
@project CpaModelAuto
@module Training export CLI
@description Exposes the daily-event to OpenAI Messages-format dataset conversion as a standalone go run command.
@logic Parse filter and directory flags, execute the deterministic exporter, print machine-readable statistics, and return a non-zero status on failure.
@dependencies internal/training
@index_tags cli, training-export, jsonl
@author holic512
*/
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"cpa-model-auto/internal/training"
)

func main() {
	input := flag.String("input", "data/model-auto-router", "directory containing events-*.jsonl files")
	output := flag.String("output", "data/model-auto-router/export", "directory for exported datasets")
	minConfidence := flag.Float64("min-confidence", 0, "minimum decision confidence from 0 to 1")
	classifierOnly := flag.Bool("classifier-only", false, "export only classifier-produced labels")
	flag.Parse()

	stats, err := training.Export(training.ExportOptions{
		InputDirectory:  *input,
		OutputDirectory: *output,
		MinConfidence:   *minConfidence,
		ClassifierOnly:  *classifierOnly,
	})
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "export training data: %v\n", err)
		os.Exit(1)
	}
	raw, _ := json.MarshalIndent(stats, "", "  ")
	_, _ = fmt.Fprintln(os.Stdout, string(raw))
}
