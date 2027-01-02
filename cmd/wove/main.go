// Command wove is Wove's command-line tool.
//
// Its commands:
//
//   - `wove prepare` regenerates the code that isn't committed,
//     internal/wovegen and .wove/types (decision 0043), so that go build, go
//     test and editors work after a fresh clone;
//   - `wove dev` serves the app on one port and rebuilds it on every change,
//     reloading the browser;
//   - `wove build` regenerates the code and builds the app as one binary, with
//     the views packed in.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"

	"github.com/gowove/wove/framework/codegen"
	"github.com/gowove/wove/framework/dev"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = `Usage: wove <command> [flags]

Commands:
  prepare   regenerate internal/wovegen and .wove/types
  dev       serve the app, rebuilding and reloading on every change
  build     regenerate the code and build the app as one binary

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
	case "build":
		return build(args[1:], stdout, stderr)
	case "dev":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return devCommand(ctx, args[1:], stdout, stderr)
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
	if _, ok := generate("prepare", *dir, *ext, stderr); !ok {
		return 1
	}
	fmt.Fprintf(stdout, "wove prepare: wrote %s, %s and %s\n", codegen.GoFile, codegen.ViewsFile, codegen.TSFile)
	return 0
}

// generate regenerates the code of the module at dir, or above it, and gives
// the module's root.
func generate(command, dir, ext string, stderr io.Writer) (string, bool) {
	root, err := moduleRoot(dir)
	if err == nil {
		var files []codegen.File
		if files, err = codegen.Generate(codegen.Config{Root: root, ViewExt: ext}); err == nil {
			err = codegen.Write(root, files)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "wove %s:\n%v\n", command, err)
		return "", false
	}
	return root, true
}

func build(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("build", flag.ContinueOnError)
	flags.SetOutput(stderr)
	ext := flags.String("ext", ".html", "the view files' extension, which the adapter decides")
	dir := flags.String("C", ".", "run in this folder, or the nearest one above it with a go.mod")
	out := flags.String("o", "", "the binary's path; by default, the module folder's name in the current folder")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	root, ok := generate("build", *dir, *ext, stderr)
	if !ok {
		return 1
	}
	if *out == "" {
		*out = filepath.Base(root)
	}
	target, err := filepath.Abs(*out)
	if err != nil {
		fmt.Fprintf(stderr, "wove build: %v\n", err)
		return 1
	}
	// -trimpath keeps the build machine's paths out of the binary.
	cmd := exec.Command("go", "build", "-trimpath", "-o", target, ".")
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(stderr, "wove build: go build failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wove build: wrote %s\n", target)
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

func devCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("dev", flag.ContinueOnError)
	flags.SetOutput(stderr)
	ext := flags.String("ext", ".html", "the view files' extension, which the adapter decides")
	dir := flags.String("C", ".", "run in this folder, or the nearest one above it with a go.mod")
	addr := flags.String("addr", "localhost:3000", "where to serve the app")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	root, err := moduleRoot(*dir)
	if err != nil {
		fmt.Fprintf(stderr, "wove dev: %v\n", err)
		return 1
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "wove dev: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wove dev: serving on http://%s\n", l.Addr())
	if err := dev.Run(ctx, dev.Config{Root: root, ViewExt: *ext, Listener: l, Log: stdout}); err != nil {
		fmt.Fprintf(stderr, "wove dev: %v\n", err)
		return 1
	}
	return 0
}
