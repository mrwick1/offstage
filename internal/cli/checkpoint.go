package cli

import (
	"encoding/json"
	"fmt"

	"github.com/hexadecimil/offstage/internal/checkpoint"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/session"
)

// runCheckpoint stores or compares named frames. Capture reads an owned
// screen only; a Bare session lives in the MCP server, so use the MCP tool.
func runCheckpoint(e *Env) int {
	fs := e.flags("checkpoint")
	run := fs.String("run", "", "run name (capture)")
	name := fs.String("name", "", "checkpoint name (capture)")
	diff := fs.Bool("diff", false, "compare: add the changed-pixel ratio and bounding box")
	if err := e.parse(fs); err != nil {
		return ExitUsage
	}
	usage := "usage: offstage checkpoint capture --run RUN --name NAME <screen> | checkpoint compare [--diff] RUN_A RUN_B NAME"
	id := session.Current()
	switch {
	case fs.Arg(0) == "capture" && fs.NArg() == 2:
		if err := checkpoint.Authorize(*run, id); err != nil {
			return e.errorf("%v", err)
		}
		if err := checkpoint.ValidName("name", *name); err != nil {
			return e.errorf("%v", err)
		}
		rec, cl, err := openScreen(fs.Arg(1))
		if err != nil {
			return e.fail(err)
		}
		if err := screen.CheckOwner(rec, id); err != nil {
			return e.fail(err)
		}
		data, err := checkpoint.Capture(cl)
		if err != nil {
			return e.fail(err)
		}
		c, err := checkpoint.Save(checkpoint.Checkpoint{Run: *run, Name: *name, Source: checkpoint.SourceScreen, Screen: rec.Name}, data, id)
		if err != nil {
			return e.fail(err)
		}
		return printJSON(e, c)
	case fs.Arg(0) == "compare" && fs.NArg() == 4:
		p, err := checkpoint.LoadPair(fs.Arg(1), fs.Arg(2), fs.Arg(3), id)
		if err != nil {
			return e.fail(err)
		}
		out := map[string]any{"a": p.A, "b": p.B}
		if *diff {
			d, err := p.Diff()
			if err != nil {
				return e.fail(err)
			}
			out["diff"] = map[string]any{"ratio": d.Ratio, "bbox": map[string]int{"x": d.BBox.Min.X, "y": d.BBox.Min.Y, "w": d.BBox.Dx(), "h": d.BBox.Dy()}}
		}
		return printJSON(e, out)
	}
	return e.errorf("%s", usage)
}

func printJSON(e *Env, v any) int {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return e.fail(err)
	}
	fmt.Fprintf(e.Stdout, "%s\n", b)
	return ExitOK
}
