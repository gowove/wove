// Command wove is Wove's command-line tool.
//
// It has one command so far: `wove prepare`, which regenerates the code that
// isn't committed, internal/wovegen and .wove/types (decision 0043), so that
// go build, go test and editors work after a fresh clone. `wove dev` and
// `wove build` follow.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/gowove/wove/framework/codegen"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = `Usage: wove <command> [flags]

Commands:
  prepare   regenerate internal/wovegen and .wove/types

Run "wove <command> -h" for a command's flags.
`

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "prepare":
		return prepare(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "wove: unknown command %q\n\n%s", args[0], usage)
	return 2
}

func prepare(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("prepare", flag.ContinueOnError)
	flags.SetOutput(stderr)
	ext := flags.String("ext", ".html", "the view files' extension, which the adapter decides")
	dir := flags.String("C", ".", "run in this folder, or the nearest one above it with a go.mod")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	root, err := moduleRoot(*dir)
	if err == nil {
		var files []codegen.File
		if files, err = codegen.Generate(codegen.Config{Root: root, ViewExt: *ext}); err == nil {
			err = codegen.Write(root, files)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "wove prepare:\n%v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wove prepare: wrote %s, %s and %s\n", codegen.GoFile, codegen.ViewsFile, codegen.TSFile)
	return 0
}

// moduleRoot is the nearest folder, from dir upwards, with a go.mod.
func moduleRoot(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod here or in any folder above; run wove prepare in a Go module")
		}
		dir = parent
	}
}
