package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cv-extractor/internal/digest"
)

// Thin CLI wrapping internal/digest (same behavior as the original script).
func main() {
	cvPath := flag.String("cv", "", "Path to the CV file (.pdf)")
	model := flag.String("model", "qwen2.5:latest", "Local Ollama model to use")
	apiURL := flag.String("api", "http://localhost:11434/api/chat", "Ollama API endpoint")
	flag.Parse()

	if *cvPath == "" {
		log.Fatal("Error: Please provide a path to a CV using the --cv flag.")
	}

	totalStart := time.Now()
	fmt.Printf("Reading CV: %s\n", *cvPath)
	stepStart := time.Now()
	text, err := digest.ExtractText(*cvPath)
	if err != nil {
		log.Fatalf("Failed to read CV: %v", err)
	}
	fmt.Printf("   extract: %s\n", time.Since(stepStart).Round(time.Millisecond))

	fmt.Printf("Processing with %s...\n", *model)
	stepStart = time.Now()
	profile, raw, err := digest.GenerateProfile(text, *model, *apiURL)
	if err != nil {
		log.Fatalf("Failed to generate profile: %v", err)
	}
	_ = profile
	fmt.Printf("   ollama:  %s\n", time.Since(stepStart).Round(time.Millisecond))

	stepStart = time.Now()
	ext := filepath.Ext(*cvPath)
	outName := strings.TrimSuffix(filepath.Base(*cvPath), ext) + "_profile.json"
	if err := os.WriteFile(outName, append(raw, '\n'), 0o644); err != nil {
		log.Fatalf("Could not write JSON: %v", err)
	}
	var pretty any
	_ = json.Unmarshal(raw, &pretty)
	fmt.Printf("   write:   %s\n", time.Since(stepStart).Round(time.Millisecond))
	fmt.Printf("Success! Profile saved to: %s\n", outName)
	fmt.Printf("total:   %s\n", time.Since(totalStart).Round(time.Millisecond))
}
