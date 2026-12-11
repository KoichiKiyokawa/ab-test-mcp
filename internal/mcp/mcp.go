package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"abflow/internal/abflow"
)

type obj = map[string]any

type ToolName string

const (
	ToolRegister ToolName = "ab_register"
	ToolNext     ToolName = "ab_next"
	ToolStatus   ToolName = "ab_status"
	ToolSQL      ToolName = "ab_sql"
)

type PendingKind string

const (
	PendingRegister    PendingKind = "register"
	PendingConfirmPlan PendingKind = "confirm_plan"
	PendingConfirmRun  PendingKind = "confirm_run"
)

type ElicitationAction string

const (
	ActionAccept  ElicitationAction = "accept"
	ActionDecline ElicitationAction = "decline"
	ActionCancel  ElicitationAction = "cancel"
)

type ProtocolVersion string

const (
	Protocol20250618 ProtocolVersion = "2025-06-18"
	Protocol20251125 ProtocolVersion = "2025-11-25"
)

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
	Kind       PendingKind
	Experiment abflow.ExperimentID
	Stage      abflow.AnalysisStage
	Cut        time.Time
	Draft      abflow.Draft
	Candidates []abflow.Candidate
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

func tool(name ToolName, desc string, s obj) obj {
	return obj{"name": string(name), "description": desc, "inputSchema": s}
}

func toolsList() []obj {
	return []obj{
		tool(ToolRegister, "Register an immutable experiment plan before experiment start. The server requests the plan directly from the user. No AI-authored plan arguments.", schema(obj{})),
		tool(ToolNext, "Run exactly the next permissible stage (historical A/A, look1, or look2). The server requests confirmation directly from the user, then queries the registered DuckDB table.", schema(obj{"id": str("Experiment ID")}, "id")),
		tool(ToolStatus, "Return the persisted experiment plan and completed reports; never calculates a new test.", schema(obj{"id": str("Experiment ID")}, "id")),
		tool(ToolSQL, "Generate deterministic DuckDB assignment SQL for a prepared per-user table. No SQL execution.", schema(obj{"id": str("Experiment ID"), "table": str("Source table"), "stage": en("Stage", string(abflow.StageAA), string(abflow.StageAB))}, "id", "table", "stage")),
	}
}

func planForm() obj {
	return formSchema(obj{
		"id":               str("実験ID"),
		"metric":           str("主要指標名・ユーザー単位の定義"),
		"population":       str("母集団・集計条件・除外条件"),
		"metric_type":      en("指標型", string(abflow.MetricMean), string(abflow.MetricBinary)),
		"direction":        en("改善方向", string(abflow.DirectionHigher), string(abflow.DirectionLower)),
		"groups":           integer("群数 (0が対照群)", 2, abflow.Buckets),
		"start":            str("実験開始日時 RFC3339 (例 2027-01-01T00:00:00+09:00)"),
		"comparison_mode":  en("比較対象", string(abflow.CompareControl), string(abflow.CompareAll)),
		"database":         str("DuckDBファイルの絶対パス"),
		"historical_table": str("事前データテーブル名"),
		"historical_end":   str("事前データの集計終了日時 RFC3339"),
		"observed_table":   str("実験データテーブル名"),
		"target_mde":       obj{"type": "number", "title": "検出したい最小効果の絶対値 (率0.01は1ポイント)", "minimum": 0},
		"use_cuped":        obj{"type": "boolean", "title": "CUPEDを使う（事前共変量 pre_metric 列が必要）", "default": false},
	}, "id", "metric", "population", "metric_type", "direction", "groups", "start", "comparison_mode", "database", "historical_table", "historical_end", "observed_table", "target_mde")
}

func candidateMessage(d abflow.Draft, cs []abflow.Candidate) string {
	cupedNote := ""
	if d.UseCUPED {
		cupedNote = " / CUPED: 有効"
	}
	msg := fmt.Sprintf("指標: %s / 母集団: %s / 目標MDE: %.6g%s。過去のユーザー数・分散から予測。全体α=0.05、各判定0.025を比較数で割る。最終判定の検出力80%%の近似値。\n", d.Metric, d.Population, d.TargetMDE, cupedNote)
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
		vr := ""
		if c.CUPEDVarianceReduction != nil {
			vr = fmt.Sprintf("、CUPED分散削減=%.1f%%", *c.CUPEDVarianceReduction)
		}
		msg += fmt.Sprintf("%d日: 判定%d/%d日、N=%d、最小群N=%d、MDE=%.6g%s%s、%s\n", c.Days, c.FirstDay, c.Days, c.HistoricalN, c.MinExpectedN, c.MDE, rel, vr, fit)
	}
	return msg + "期間を選択し、計画を固定することに同意してください。途中判定は採用確定せず、最終判定で判断します。"
}

func strict(b []byte, v any) error {
	if len(b) == 0 {
		b = []byte("{}")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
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

func Serve(s abflow.Store, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	enc := json.NewEncoder(out)
	send := func(v obj) error { v["jsonrpc"] = "2.0"; return enc.Encode(v) }
	reply := func(id json.RawMessage, result any) error { return send(obj{"id": id, "result": result}) }
	rpcError := func(id json.RawMessage, code int, msg string) error {
		return send(obj{"id": id, "error": obj{"code": code, "message": msg}})
	}
	toolReply := func(id json.RawMessage, v any, err error) error {
		if err != nil {
			return reply(id, obj{"isError": true, "content": []obj{{"type": "text", "text": err.Error()}}})
		}
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return rpcError(id, -32603, err.Error())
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
		if err := json.Unmarshal(scanner.Bytes(), &q); err != nil {
			if err = rpcError(nil, -32700, "invalid JSON"); err != nil {
				return err
			}
			continue
		}
		if q.JSONRPC != "2.0" {
			if err := rpcError(q.ID, -32600, "invalid JSON-RPC version"); err != nil {
				return err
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
				Action  ElicitationAction `json:"action"`
				Content json.RawMessage   `json:"content"`
				Meta    json.RawMessage   `json:"_meta,omitempty"`
			}
			var v any
			var err error
			if len(q.Error) > 0 {
				err = fmt.Errorf("elicitation error; no changes made")
			} else if err = strict(q.Result, &response); err == nil {
				if response.Action != ActionAccept {
					err = fmt.Errorf("user declined or cancelled; no changes made")
				} else {
					switch p.Kind {
					case PendingRegister:
						var draft abflow.Draft
						if err = strict(response.Content, &draft); err == nil {
							var cs []abflow.Candidate
							cs, err = s.Candidates(draft)
							if err == nil {
								seq++
								p.serverID = fmt.Sprintf("abflow-elicitation-%d", seq)
								p.Kind = PendingConfirmPlan
								p.Draft = draft
								p.Candidates = cs
								pending = p
								if err = send(obj{
									"id":     p.serverID,
									"method": "elicitation/create",
									"params": obj{
										"message": candidateMessage(draft, cs),
										"requestedSchema": formSchema(obj{
											"days":    en("実験期間（日）", "7", "14", "21"),
											"confirm": obj{"type": "boolean", "title": "計画・データ定義を確認し、固定することに同意します"},
										}, "days", "confirm"),
									},
								}); err != nil {
									return err
								}
								continue
							}
						}
					case PendingConfirmPlan:
						var a struct {
							Days    string `json:"days"`
							Confirm bool   `json:"confirm"`
						}
						if err = strict(response.Content, &a); err == nil {
							var days abflow.DurationDays
							days, err = abflow.ParseDurationDays(a.Days)
							if err == nil {
								v, err = s.RegisterDraft(p.Draft, p.Candidates, days, a.Confirm)
							}
						}
					case PendingConfirmRun:
						var a struct {
							Confirm bool `json:"confirm"`
						}
						if err = strict(response.Content, &a); err == nil {
							if !a.Confirm {
								err = fmt.Errorf("data not confirmed; no changes made")
							} else {
								v, err = s.RunDuck(p.Experiment, p.Stage, p.Cut)
							}
						}
					}
				}
			}
			if err = toolReply(p.clientID, v, err); err != nil {
				return err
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
				if err := rpcError(p.clientID, -32800, "request cancelled"); err != nil {
					return err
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
				if err := rpcError(q.ID, -32600, "already initialized"); err != nil {
					return err
				}
				continue
			}
			var a struct {
				Protocol     ProtocolVersion            `json:"protocolVersion"`
				Capabilities map[string]json.RawMessage `json:"capabilities"`
			}
			if err := json.Unmarshal(q.Params, &a); err != nil {
				if err = rpcError(q.ID, -32602, "invalid initialize"); err != nil {
					return err
				}
				continue
			}
			version := Protocol20251125
			if a.Protocol == Protocol20250618 {
				version = a.Protocol
			}
			form = hasForm(a.Capabilities)
			negotiated = true
			if err := reply(q.ID, obj{
				"protocolVersion": string(version),
				"capabilities":    obj{"tools": obj{}},
				"serverInfo":      obj{"name": "abflow", "version": "0.1.0"},
				"instructions":    "Call ab_register, then ab_next for each allowed stage. User forms are required; never substitute AI-generated answers.",
			}); err != nil {
				return err
			}
		case "ping":
			if err := reply(q.ID, obj{}); err != nil {
				return err
			}
		case "tools/list":
			if !initialized {
				if err := rpcError(q.ID, -32600, "initialize first"); err != nil {
					return err
				}
				continue
			}
			if err := reply(q.ID, obj{"tools": toolsList()}); err != nil {
				return err
			}
		case "tools/call":
			if !initialized {
				if err := rpcError(q.ID, -32600, "initialize first"); err != nil {
					return err
				}
				continue
			}
			if pending != nil {
				if err := toolReply(q.ID, nil, fmt.Errorf("another user form is pending")); err != nil {
					return err
				}
				continue
			}
			var call struct {
				Name ToolName        `json:"name"`
				Args json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(q.Params, &call); err != nil {
				if err = rpcError(q.ID, -32602, "invalid tool call"); err != nil {
					return err
				}
				continue
			}
			var v any
			var err error
			var a struct {
				ID abflow.ExperimentID `json:"id"`
			}
			var request obj
			var next pendingCall
			switch call.Name {
			case ToolStatus:
				if err = strict(call.Args, &a); err == nil {
					v, err = s.PublicStatus(a.ID)
				}
			case ToolSQL:
				var x struct {
					ID    abflow.ExperimentID    `json:"id"`
					Table abflow.TableName       `json:"table"`
					Stage abflow.AssignmentStage `json:"stage"`
				}
				if err = strict(call.Args, &x); err == nil {
					var st abflow.State
					st, err = s.Load(x.ID)
					if err == nil {
						v, err = abflow.AssignmentSQL(st.Plan, x.Table, x.Stage)
					}
				}
			case ToolRegister:
				var x struct{}
				if err = strict(call.Args, &x); err == nil {
					request = obj{
						"message":         "実験開始前に計画を登録します。過去7/14/21日分の集計済みテーブルからMDEを算出し、期間の同意を別途求めます。A/Aは別saltで1回、A/Bは2回。全体α=0.05、各回0.025、SRM閾値0.001。",
						"requestedSchema": planForm(),
					}
					next = pendingCall{Kind: PendingRegister}
				}
			case ToolNext:
				if err = strict(call.Args, &a); err == nil {
					var st abflow.State
					st, err = s.Load(a.ID)
					if err == nil {
						var stage abflow.AnalysisStage
						var cut time.Time
						stage, cut, err = st.Next(s.NowUTC())
						if err == nil {
							msg := fmt.Sprintf("実験 %s / %s / 指標 %s / カットオフ %s。", a.ID, stage, st.Plan.Metric, cut.Format(time.RFC3339))
							if stage == abflow.AnalysisAA {
								msg += "開始前の登録済み履歴スナップショットを使います。"
							} else {
								msg += "実験開始からカットオフまでの累積スナップショットを使います。実際の割付ログを含めてください。"
							}
							msg += "未購入・未発生の0を含め、登録条件と一致するDuckDBテーブルを確認してください。"
							request = obj{
								"message": msg,
								"requestedSchema": formSchema(obj{
									"confirm": obj{"type": "boolean", "title": "データが登録条件と対象期間に一致することを確認しました"},
								}, "confirm"),
							}
							next = pendingCall{Kind: PendingConfirmRun, Experiment: a.ID, Stage: stage, Cut: cut}
						}
					}
				}
			default:
				err = fmt.Errorf("unknown tool %s", call.Name)
			}
			if request != nil && err == nil {
				if !form {
					err = fmt.Errorf("client does not advertise MCP form elicitation; refusing to proceed")
				} else {
					seq++
					next.serverID = fmt.Sprintf("abflow-elicitation-%d", seq)
					next.clientID = q.ID
					pending = &next
					if err = send(obj{"id": next.serverID, "method": "elicitation/create", "params": request}); err != nil {
						return err
					}
					continue
				}
			}
			if err = toolReply(q.ID, v, err); err != nil {
				return err
			}
		default:
			if err := rpcError(q.ID, -32601, "method not found"); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}
