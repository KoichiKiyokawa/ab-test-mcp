package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

func main() {
	if e := runMain(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func runMain() error {
	home, e := os.UserConfigDir()
	if e != nil {
		return e
	}
	flags := flag.NewFlagSet("abflow", flag.ContinueOnError)
	dir := flags.String("state", filepath.Join(home, "abflow"), "state directory")
	if e = flags.Parse(os.Args[1:]); e != nil {
		return e
	}
	a := flags.Args()
	if len(a) == 0 {
		return fmt.Errorf("usage: abflow [-state DIR] serve|status ID|sql ID TABLE aa|ab|assign ID aa|ab USER_ID")
	}
	s := Store{Dir: *dir}
	var v any
	switch a[0] {
	case "serve":
		if len(a) != 1 {
			return fmt.Errorf("serve takes no arguments")
		}
		return serve(s, os.Stdin, os.Stdout)
	case "status":
		if len(a) != 2 {
			return fmt.Errorf("status ID")
		}
		v, e = s.publicStatus(a[1])
		if e != nil {
			return e
		}
	case "sql":
		if len(a) != 4 {
			return fmt.Errorf("sql ID TABLE aa|ab")
		}
		st, e := s.load(a[1])
		if e != nil {
			return e
		}
		q, e := assignmentSQL(st.Plan, a[2], a[3])
		if e != nil {
			return e
		}
		fmt.Println(q)
		return nil
	case "assign":
		if len(a) != 4 {
			return fmt.Errorf("assign ID aa|ab USER_ID")
		}
		st, e := s.load(a[1])
		if e != nil {
			return e
		}
		salt := st.Plan.Salt
		if a[2] == "aa" {
			salt += "-aa"
		} else if a[2] != "ab" {
			return fmt.Errorf("stage must be aa or ab")
		}
		fmt.Println(strconv.Itoa(group(salt, a[3], st.Plan.Groups)))
		return nil
	default:
		return fmt.Errorf("unknown command %s", a[0])
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
