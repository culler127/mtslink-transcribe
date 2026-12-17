package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("mtslink-transcribe", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	model := fs.String("model", "", "путь к ggml-модели whisper")
	lang := fs.String("language", "ru", "язык whisper, или auto")
	session := fs.String("session-id", "", "cookie sessionId, если запись закрытая")
	out := fs.String("o", "", "файл txt")
	asJSON := fs.Bool("json", false, "рядом записать json")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "использование: mtslink-transcribe URL [--model PATH] [--language ru] [--session-id ID] [-o FILE] [--json]\n")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	eventID, recordID, err := parseRecordURL(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	modelPath := *model
	if modelPath == "" {
		modelPath, err = defaultModel()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	txt := *out
	if txt == "" {
		id := recordID
		if id == "" {
			id = eventID
		}
		txt = "mtslink-" + id + ".txt"
	}
	if filepath.Ext(txt) == "" {
		txt += ".txt"
	}
	segs, _, err := process(context.Background(), eventID, recordID, *session, modelPath, *lang)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	jsonPath, err := writeOutputs(txt, segs, *asJSON)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(txt)
	if jsonPath != "" {
		fmt.Println(jsonPath)
	}
	return 0
}
