package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

type obj = map[string]any
type RPC struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}
type pendingCall struct {
	clientID   json.RawMessage
	serverID   string
	Name       string
	Experiment string
	Stage      string
	Cut        time.Time
	Draft      Draft
	Candidates []Candidate
}

func schema(props obj, required ...string) obj {
	if required == nil {
		required = []string{}
	}
	return obj{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}
func formSchema(props obj, required ...string) obj {
	v := schema(props, required...)
	delete(v, "additionalProperties")
	return v
}
func str(title string) obj { return obj{"type": "string", "title": title} }
func integer(title string, min, max int) obj {
	return obj{"type": "integer", "title": title, "minimum": min, "maximum": max}
}
func en(title string, values ...string) obj {
	return obj{"type": "string", "title": title, "enum": values}
}
func tool(name, desc string, s obj) obj {
	return obj{"name": name, "description": desc, "inputSchema": s}
}
func toolsList() []obj {
	return []obj{
		tool("ab_register", "Register an immutable experiment plan before experiment start. The server requests the plan directly from the user. No AI-authored plan arguments.", schema(obj{})),
		tool("ab_next", "Run exactly the next permissible stage (historical A/A, look1, or look2). The server requests confirmation directly from the user, then queries the registered DuckDB table.", schema(obj{"id": str("Experiment ID")}, "id")),
		tool("ab_status", "Return the persisted experiment plan and completed reports; never calculates a new test.", schema(obj{"id": str("Experiment ID")}, "id")),
		tool("ab_sql", "Generate deterministic DuckDB assignment SQL for a prepared per-user table. No SQL execution.", schema(obj{"id": str("Experiment ID"), "table": str("Source table"), "stage": en("Stage", "aa", "ab")}, "id", "table", "stage")),
	}
}
func planForm() obj {
	return formSchema(obj{"id": str("実験ID"), "metric": str("主要指標名・ユーザー単位の定義"), "population": str("母集団・集計条件・除外条件"), "metric_type": en("指標型", "mean", "binary"), "direction": en("改善方向", "higher", "lower"), "groups": integer("群数 (0が対照群)", 2, 10000), "start": str("実験開始日時 RFC3339 (例 2027-01-01T00:00:00+09:00)"), "comparison_mode": en("比較対象", "control", "all"), "database": str("DuckDBファイルの絶対パス"), "historical_table": str("事前データテーブル名"), "historical_end": str("事前データの集計終了日時 RFC3339"), "observed_table": str("実験データテーブル名"), "target_mde": obj{"type": "number", "title": "検出したい最小効果の絶対値 (率0.01は1ポイント)", "minimum": 0}}, "id", "metric", "population", "metric_type", "direction", "groups", "start", "comparison_mode", "database", "historical_table", "historical_end", "observed_table", "target_mde")
}
func candidateMessage(d Draft, cs []Candidate) string {
	msg := fmt.Sprintf("指標: %s / 母集団: %s / 目標MDE: %.6g。過去のユーザー数・分散から予測。全体α=0.05、各判定0.025を比較数で割る。最終判定の検出力80%%の近似値。\n", d.Metric, d.Population, d.TargetMDE)
	for _, c := range cs {
		fit := "目標未達"
		if c.MDE <= d.TargetMDE {
			fit = "目標達成見込み"
		}
		if c.MinExpectedN < 30 {
			fit = "選択不可（最小群30人未満）"
		}
		rel := ""
		if c.Relative != nil {
			rel = fmt.Sprintf(" (相対 %.3g%%)", *c.Relative)
		}
		msg += fmt.Sprintf("%d日: 判定%d/%d日、N=%d、最小群N=%d、MDE=%.6g%s、%s\n", c.Days, c.FirstDay, c.Days, c.HistoricalN, c.MinExpectedN, c.MDE, rel, fit)
	}
	return msg + "期間を選択し、計画を固定することに同意してください。途中判定は採用確定せず、最終判定で判断します。"
}
func strict(b []byte, v any) error {
	if len(b) == 0 {
		b = []byte("{}")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		return fmt.Errorf("trailing JSON")
	}
	return nil
}
func hasForm(c map[string]json.RawMessage) bool {
	b, ok := c["elicitation"]
	if !ok {
		return false
	}
	var modes map[string]json.RawMessage
	if json.Unmarshal(b, &modes) != nil || modes == nil {
		return false
	}
	_, form := modes["form"]
	return len(modes) == 0 || form
}
func serve(s Store, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	enc := json.NewEncoder(out)
	send := func(v obj) error { v["jsonrpc"] = "2.0"; return enc.Encode(v) }
	reply := func(id json.RawMessage, result any) error { return send(obj{"id": id, "result": result}) }
	rpcError := func(id json.RawMessage, code int, msg string) error {
		return send(obj{"id": id, "error": obj{"code": code, "message": msg}})
	}
	toolReply := func(id json.RawMessage, v any, e error) error {
		if e != nil {
			return reply(id, obj{"isError": true, "content": []obj{{"type": "text", "text": e.Error()}}})
		}
		b, e := json.MarshalIndent(v, "", "  ")
		if e != nil {
			return rpcError(id, -32603, e.Error())
		}
		return reply(id, obj{"content": []obj{{"type": "text", "text": string(b)}}})
	}
	initialized := false
	negotiated := false
	form := false
	seq := 0
	var pending *pendingCall
	for scanner.Scan() {
		var q RPC
		if e := json.Unmarshal(scanner.Bytes(), &q); e != nil {
			if e = rpcError(nil, -32700, "invalid JSON"); e != nil {
				return e
			}
			continue
		}
		if q.JSONRPC != "2.0" {
			if e := rpcError(q.ID, -32600, "invalid JSON-RPC version"); e != nil {
				return e
			}
			continue
		}
		if q.Method == "" {
			if pending == nil {
				continue
			}
			var rid string
			if json.Unmarshal(q.ID, &rid) != nil || rid != pending.serverID {
				continue
			}
			p := pending
			pending = nil
			var response struct {
				Action  string          `json:"action"`
				Content json.RawMessage `json:"content"`
				Meta    json.RawMessage `json:"_meta,omitempty"`
			}
			var v any
			var e error
			if len(q.Error) > 0 {
				e = fmt.Errorf("elicitation error; no changes made")
			} else if e = strict(q.Result, &response); e == nil {
				if response.Action != "accept" {
					e = fmt.Errorf("user declined or cancelled; no changes made")
				} else if p.Name == "ab_register" {
					var draft Draft
					if e = strict(response.Content, &draft); e == nil {
						var cs []Candidate
						cs, e = s.candidates(draft)
						if e == nil {
							seq++
							p.serverID = fmt.Sprintf("abflow-elicitation-%d", seq)
							p.Name = "ab_confirm_plan"
							p.Draft = draft
							p.Candidates = cs
							pending = p
							if e = send(obj{"id": p.serverID, "method": "elicitation/create", "params": obj{"message": candidateMessage(draft, cs), "requestedSchema": formSchema(obj{"days": en("実験期間（日）", "7", "14", "21"), "confirm": obj{"type": "boolean", "title": "計画・データ定義を確認し、固定することに同意します"}}, "days", "confirm")}}); e != nil {
								return e
							}
							continue
						}
					}
				} else if p.Name == "ab_confirm_plan" {
					var a struct {
						Days    string `json:"days"`
						Confirm bool   `json:"confirm"`
					}
					if e = strict(response.Content, &a); e == nil {
						days := 0
						switch a.Days {
						case "7":
							days = 7
						case "14":
							days = 14
						case "21":
							days = 21
						}
						v, e = s.registerDraft(p.Draft, p.Candidates, days, a.Confirm)
					}
				} else {
					var a struct {
						Confirm bool `json:"confirm"`
					}
					if e = strict(response.Content, &a); e == nil {
						if !a.Confirm {
							e = fmt.Errorf("data not confirmed; no changes made")
						} else {
							v, e = s.runDuck(p.Experiment, p.Stage, p.Cut)
						}
					}
				}
			}
			if e = toolReply(p.clientID, v, e); e != nil {
				return e
			}
			continue
		}
		if q.Method == "notifications/initialized" {
			initialized = negotiated
			continue
		}
		if q.Method == "notifications/cancelled" {
			var a struct {
				ID json.RawMessage `json:"requestId"`
			}
			_ = json.Unmarshal(q.Params, &a)
			if pending != nil && string(a.ID) == string(pending.clientID) {
				p := pending
				pending = nil
				if e := rpcError(p.clientID, -32800, "request cancelled"); e != nil {
					return e
				}
			}
			continue
		}
		if len(q.ID) == 0 {
			continue
		}
		switch q.Method {
		case "initialize":
			if negotiated {
				if e := rpcError(q.ID, -32600, "already initialized"); e != nil {
					return e
				}
				continue
			}
			var a struct {
				Protocol     string                     `json:"protocolVersion"`
				Capabilities map[string]json.RawMessage `json:"capabilities"`
			}
			if e := json.Unmarshal(q.Params, &a); e != nil {
				if e = rpcError(q.ID, -32602, "invalid initialize"); e != nil {
					return e
				}
				continue
			}
			version := "2025-11-25"
			if a.Protocol == "2025-06-18" {
				version = a.Protocol
			}
			form = hasForm(a.Capabilities)
			negotiated = true
			if e := reply(q.ID, obj{"protocolVersion": version, "capabilities": obj{"tools": obj{}}, "serverInfo": obj{"name": "abflow", "version": "0.1.0"}, "instructions": "Call ab_register, then ab_next for each allowed stage. User forms are required; never substitute AI-generated answers."}); e != nil {
				return e
			}
		case "ping":
			if e := reply(q.ID, obj{}); e != nil {
				return e
			}
		case "tools/list":
			if !initialized {
				if e := rpcError(q.ID, -32600, "initialize first"); e != nil {
					return e
				}
				continue
			}
			if e := reply(q.ID, obj{"tools": toolsList()}); e != nil {
				return e
			}
		case "tools/call":
			if !initialized {
				if e := rpcError(q.ID, -32600, "initialize first"); e != nil {
					return e
				}
				continue
			}
			if pending != nil {
				if e := toolReply(q.ID, nil, fmt.Errorf("another user form is pending")); e != nil {
					return e
				}
				continue
			}
			var call struct {
				Name string          `json:"name"`
				Args json.RawMessage `json:"arguments"`
			}
			if e := json.Unmarshal(q.Params, &call); e != nil {
				if e = rpcError(q.ID, -32602, "invalid tool call"); e != nil {
					return e
				}
				continue
			}
			var v any
			var e error
			var a struct {
				ID string `json:"id"`
			}
			var request obj
			var next pendingCall
			switch call.Name {
			case "ab_status":
				if e = strict(call.Args, &a); e == nil {
					v, e = s.publicStatus(a.ID)
				}
			case "ab_sql":
				var x struct {
					ID    string `json:"id"`
					Table string `json:"table"`
					Stage string `json:"stage"`
				}
				if e = strict(call.Args, &x); e == nil {
					var st State
					st, e = s.load(x.ID)
					if e == nil {
						v, e = assignmentSQL(st.Plan, x.Table, x.Stage)
					}
				}
			case "ab_register":
				var x struct{}
				if e = strict(call.Args, &x); e == nil {
					request = obj{"message": "実験開始前に計画を登録します。過去7/14/21日分の集計済みテーブルからMDEを算出し、期間の同意を別途求めます。A/Aは別saltで1回、A/Bは2回。全体α=0.05、各回0.025、SRM閾値0.001。", "requestedSchema": planForm()}
					next = pendingCall{Name: call.Name}
				}
			case "ab_next":
				if e = strict(call.Args, &a); e == nil {
					var st State
					st, e = s.load(a.ID)
					if e == nil {
						var stage string
						var cut time.Time
						stage, cut, e = st.next(s.now())
						if e == nil {
							msg := fmt.Sprintf("実験 %s / %s / 指標 %s / カットオフ %s。", a.ID, stage, st.Plan.Metric, cut.Format(time.RFC3339))
							if stage == "aa" {
								msg += "開始前の登録済み履歴スナップショットを使います。"
							} else {
								msg += "実験開始からカットオフまでの累積スナップショットを使います。実際の割付ログを含めてください。"
							}
							msg += "未購入・未発生の0を含め、登録条件と一致するDuckDBテーブルを確認してください。"
							request = obj{"message": msg, "requestedSchema": formSchema(obj{"confirm": obj{"type": "boolean", "title": "データが登録条件と対象期間に一致することを確認しました"}}, "confirm")}
							next = pendingCall{Name: call.Name, Experiment: a.ID, Stage: stage, Cut: cut}
						}
					}
				}
			default:
				e = fmt.Errorf("unknown tool %s", call.Name)
			}
			if request != nil && e == nil {
				if !form {
					e = fmt.Errorf("client does not advertise MCP form elicitation; refusing to proceed")
				} else {
					seq++
					next.serverID = fmt.Sprintf("abflow-elicitation-%d", seq)
					next.clientID = q.ID
					pending = &next
					if e = send(obj{"id": next.serverID, "method": "elicitation/create", "params": request}); e != nil {
						return e
					}
					continue
				}
			}
			if e = toolReply(q.ID, v, e); e != nil {
				return e
			}
		default:
			if e := rpcError(q.ID, -32601, "method not found"); e != nil {
				return e
			}
		}
	}
	return scanner.Err()
}
