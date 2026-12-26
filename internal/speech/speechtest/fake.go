// Package speechtest replaces the whisper command in tests, which run without a
// speech model.
package speechtest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const env = "MONTAGO_FAKE_WHISPER"

// Main is a TestMain that lets the test binary act as whisper.
func Main(m *testing.M) {
	if file := os.Getenv(env); file != "" && len(os.Args) > 2 && os.Args[2] == "--model" {
		if err := act(file, os.Args); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func act(file string, args []string) error {
	st, err := os.Stat(args[1])
	if err != nil || st.Size() < 100 {
		return fmt.Errorf("no recording: %v", err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	runs, err := os.OpenFile(file+".runs", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	fmt.Fprintln(runs, strings.Join(args[2:], " "))
	runs.Close()
	for i, a := range args {
		if a == "--output_dir" {
			return os.WriteFile(filepath.Join(args[i+1], strings.TrimSuffix(filepath.Base(args[1]), ".wav")+".json"), data, 0o644)
		}
	}
	return fmt.Errorf("no output directory")
}

// Word is text with its times in seconds.
type Word struct {
	Word       string  `json:"word"`
	Start      float64 `json:"start"`
	End        float64 `json:"end"`
	Confidence float64 `json:"probability"`
}

// Install makes whisper recognize the given sentences in any recording. The
// function returned lists the runs so far.
func Install(t *testing.T, sentences ...[]Word) func() []string {
	t.Helper()
	dir := t.TempDir()
	type segment struct {
		Words []Word `json:"words"`
	}
	out := struct {
		Language string    `json:"language"`
		Segments []segment `json:"segments"`
	}{Language: "en"}
	for _, s := range sentences {
		out.Segments = append(out.Segments, segment{s})
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "result.json")
	for path, data := range map[string][]byte{file: b, filepath.Join(dir, "small.pt"): nil} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(env, file)
	t.Setenv("MONTAGO_WHISPER", bin)
	t.Setenv("MONTAGO_WHISPER_MODELS", dir)
	return func() []string {
		b, _ := os.ReadFile(file + ".runs")
		return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
	}
}
