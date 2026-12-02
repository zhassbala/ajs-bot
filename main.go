package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"cv-extractor/internal/config"
	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/openai"

	"github.com/joho/godotenv"
)

func main() {
	cvPath := flag.String("cv", "", "Path to the CV PDF")
	flag.Parse()
	if *cvPath == "" {
		log.Fatal("Provide a PDF with -cv.")
	}

	_ = godotenv.Load()
	key, model := config.OpenAISettings()
	if key == "" {
		log.Fatal("OPENAI_API_KEY is required.")
	}
	cfg, err := config.LoadAdmin()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	text, err := digest.ExtractText(*cvPath)
	if err != nil {
		log.Fatal("Could not extract text from the CV PDF.")
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal("Could not connect to PostgreSQL for OpenAI budget tracking.")
	}
	defer pool.Close()

	ai := jobs.NewAIService(openai.NewClient(key, openai.WithModel(model)), db.NewLLMBudgetRepo(pool))
	profile, err := ai.GenerateProfile(ctx, text)
	if err != nil {
		log.Fatal(err)
	}
	raw, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		log.Fatal("Could not encode the CV profile.")
	}
	outName := strings.TrimSuffix(filepath.Base(*cvPath), filepath.Ext(*cvPath)) + "_profile.json"
	f, err := os.OpenFile(outName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		log.Fatal(err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		log.Fatal(err)
	}
	_, err = f.Write(append(raw, '\n'))
	closeErr := f.Close()
	if err != nil {
		log.Fatal(err)
	}
	if closeErr != nil {
		log.Fatal(closeErr)
	}
	fmt.Printf("Profile saved to %s\n", outName)
}
