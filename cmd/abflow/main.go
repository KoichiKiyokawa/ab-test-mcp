package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"abflow/internal/abflow"
	"abflow/internal/mcp"
)

type Command string

const (
	CmdServe  Command = "serve"
	CmdStatus Command = "status"
	CmdReport Command = "report"
	CmdSQL    Command = "sql"
	CmdAssign Command = "assign"
)

func main() {
	if err := runMain(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runMain() error {
	home, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	return run(os.Args[1:], filepath.Join(home, "abflow"), os.Stdin, os.Stdout)
}

func run(rawArgs []string, defaultDir string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("abflow", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("state", defaultDir, "state directory")
	if err := flags.Parse(rawArgs); err != nil {
		return err
	}
	args := flags.Args()
	if len(args) == 0 {
		return fmt.Errorf("usage: abflow [-state DIR] serve|status ID|report ID [--synthetic]|sql ID TABLE aa|ab|assign ID aa|ab USER_ID")
	}
	store := abflow.Store{Dir: *dir}
	var res any
	switch Command(args[0]) {
	case CmdServe:
		if len(args) != 1 {
			return fmt.Errorf("serve takes no arguments")
		}
		return mcp.Serve(store, in, out)
	case CmdStatus:
		if len(args) != 2 {
			return fmt.Errorf("status ID")
		}
		id, err := abflow.ParseExperimentID(args[1])
		if err != nil {
			return err
		}
		res, err = store.PublicStatus(id)
		if err != nil {
			return err
		}
	case CmdReport:
		synthetic := len(args) == 3 && args[2] == "--synthetic"
		if len(args) != 2 && !synthetic {
			return fmt.Errorf("report ID [--synthetic]")
		}
		id, err := abflow.ParseExperimentID(args[1])
		if err != nil {
			return err
		}
		res, err = store.ExportHTML(id, synthetic)
		if err != nil {
			return err
		}
	case CmdSQL:
		if len(args) != 4 {
			return fmt.Errorf("sql ID TABLE aa|ab")
		}
		id, err := abflow.ParseExperimentID(args[1])
		if err != nil {
			return err
		}
		table, err := abflow.ParseTableName(args[2])
		if err != nil {
			return err
		}
		stage, err := abflow.ParseAssignmentStage(args[3])
		if err != nil {
			return err
		}
		st, err := store.Load(id)
		if err != nil {
			return err
		}
		q, err := abflow.AssignmentSQL(st.Plan, table, stage)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, q)
		return err
	case CmdAssign:
		if len(args) != 4 {
			return fmt.Errorf("assign ID aa|ab USER_ID")
		}
		id, err := abflow.ParseExperimentID(args[1])
		if err != nil {
			return err
		}
		stage, err := abflow.ParseAssignmentStage(args[2])
		if err != nil {
			return err
		}
		uid, err := abflow.ParseUserID(args[3])
		if err != nil {
			return err
		}
		st, err := store.Load(id)
		if err != nil {
			return err
		}
		g, err := abflow.Group(st.Plan.Salt, stage, uid, st.Plan.Groups)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, strconv.Itoa(int(g)))
		return err
	default:
		return fmt.Errorf("unknown command %s", args[0])
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}
