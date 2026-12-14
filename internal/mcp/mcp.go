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
	ToolKPIAdd   ToolName = "ab_kpi_add"
	ToolNext     ToolName = "ab_next"
	ToolStatus   ToolName = "ab_status"
	ToolReport   ToolName = "ab_report"
	ToolSQL      ToolName = "ab_sql"
)

type PendingKind string

const (
	PendingRegister   PendingKind = "register"
	PendingConfirmKPI PendingKind = "confirm_kpi"
	PendingConfirmRun PendingKind = "confirm_run"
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
	clientID     json.RawMessage
	serverID     string
	Kind         PendingKind
	Experiment   abflow.ExperimentID
	Stage        abflow.AnalysisStage
	Cut          time.Time
	Registration registration
	KPI          abflow.KPI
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

func en(title string, values ...string) obj {
	return obj{"type": "string", "title": title, "enum": values}
}

func tool(name ToolName, desc string, s obj) obj {
	return obj{"name": string(name), "description": desc, "inputSchema": s}
}

func toolsList() []obj {
	return []obj{
		tool(ToolRegister, "Register an experiment through Japanese forms. Pass sample=true when requested, or relay goal, metric, database and non_inferiority only if the user already stated them. The user confirms the final plan.", registerSchema()),
		tool(ToolKPIAdd, "Add a reusable team KPI. For 「KPIを足す」 without details, ask in chat what the user wants to measure, e.g. 「何を測りたいですか？ たとえば『返品したユーザーの割合を減らしたい』です」. Once described, prepare the draft from the conversation and pass it to this tool. Ask one plain-language question in chat if the meaning or desired direction is unclear. The user confirms the proposed KPI once in Japanese.", kpiDraftSchema()),
		tool(ToolNext, "Run one allowed stage after the user confirms the data. Run look2 only if look1 returned CONTINUE. COMPLETE at either look is terminal. Review saved results using ab_status.", schema(obj{"id": str("Experiment ID")}, "id")),
		tool(ToolStatus, "Return the persisted experiment plan and completed reports; never calculates a new test.", schema(obj{"id": str("Experiment ID")}, "id")),
		tool(ToolReport, "Write a local HTML summary of the saved plan and any results at any stage. Returns the file path without rerunning tests or sending data externally. For two groups, optionally provide both local PNG or JPEG paths to embed A and B examples.", schema(obj{
			"id":        str("Experiment ID"),
			"image_a":   str("Absolute local path to the A image (current version)"),
			"image_b":   str("Absolute local path to the B image (changed version)"),
			"synthetic": obj{"type": "boolean", "description": "Set true only for known synthetic data. Built-in samples are labeled automatically."},
		}, "id")),
		tool(ToolSQL, "Generate deterministic DuckDB assignment SQL for a prepared per-user table. No SQL execution.", schema(obj{"id": str("Experiment ID"), "table": str("Source table"), "stage": en("Stage", string(abflow.StageAA), string(abflow.StageAB))}, "id", "table", "stage")),
	}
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
	sendForm := func(p *pendingCall, request obj) error {
		seq++
		p.serverID = fmt.Sprintf("abflow-elicitation-%d", seq)
		pending = p
		return send(obj{"id": p.serverID, "method": "elicitation/create", "params": request})
	}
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
				err = fmt.Errorf("確認フォームを読み取れなかったため、処理を取り消しました")
			} else if err = strict(q.Result, &response); err == nil {
				if response.Action != ActionAccept {
					err = fmt.Errorf("フォームが取り消されたため、変更はありません")
				} else {
					switch p.Kind {
					case PendingRegister:
						var request obj
						request, v, err = p.Registration.advance(s, response.Content)
						if request != nil && err == nil {
							if err = sendForm(p, request); err != nil {
								return err
							}
							continue
						}
					case PendingConfirmKPI:
						v, err = confirmKPI(s, p.KPI, response.Content)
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
				"instructions":    "For a new KPI, ask in chat what to measure if unclear, then pass the conversation-based draft to ab_kpi_add. Call ab_register, then ab_next for each allowed stage. Only relay values the user already provided. Wait for the user to answer every form. Run look2 only after CONTINUE at look1. COMPLETE ends testing even at look1. On completion, call ab_report and give the user a link to the local HTML file. Report a winner only if the completed report has best_group. For non-inferiority plans, report non-inferiority only for groups listed in non_inferior_to_control and do not claim superiority. If a report contains sales_guardrail_pending_review, report the primary results and defer adoption until sales are verified.",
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
			case ToolReport:
				// Distinguish omitted options from explicit JSON null.
				x := struct {
					ID        abflow.ExperimentID `json:"id"`
					Synthetic *bool               `json:"synthetic"`
					ImageA    json.RawMessage     `json:"image_a"`
					ImageB    json.RawMessage     `json:"image_b"`
				}{Synthetic: new(bool)}
				if err = strict(call.Args, &x); err != nil {
					break
				}
				if x.Synthetic == nil {
					err = fmt.Errorf("synthetic must be a boolean")
					break
				}
				var imageA, imageB string
				if x.ImageA != nil || x.ImageB != nil {
					if json.Unmarshal(x.ImageA, &imageA) != nil || json.Unmarshal(x.ImageB, &imageB) != nil || imageA == "" || imageB == "" {
						err = fmt.Errorf("image_a and image_b must both be nonempty strings")
						break
					}
				}
				v, err = s.ExportHTMLWithImages(x.ID, *x.Synthetic, imageA, imageB)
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
				var args registerArgs
				if err = strict(call.Args, &args); err == nil {
					next.Kind = PendingRegister
					request, err = next.Registration.start(s, args)
				}
			case ToolKPIAdd:
				var args kpiDraftArgs
				if err = strict(call.Args, &args); err == nil {
					var question string
					next.KPI, question, err = args.draft()
					if question != "" {
						v = obj{"question": question}
					} else if err == nil {
						next.Kind = PendingConfirmKPI
						request = kpiConfirmForm(next.KPI)
					}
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
							label := "中間判定"
							if stage == abflow.AnalysisAA {
								label = "開始前の確認（A/Aテスト）"
								if st.Plan.SeedFinder != nil {
									label = "本番用の割り付けの事前確認"
								}
							} else if stage == abflow.AnalysisLook2 {
								label = "本分析（最終判定）"
							}
							msg := fmt.Sprintf("%sを実行しますか？\n実験：%s\n指標：%s\n集計終了日時：%s。", label, a.ID, st.Plan.Metric, abflow.DisplayTime(cut))
							if stage == abflow.AnalysisAA {
								msg += "登録時と同じ過去データを使います。"
								if st.Plan.SeedFinder != nil {
									msg += "割り付けの選定にも使ったため、独立した検定は行いません。"
								}
							} else {
								msg += "実験開始から集計終了日時までのデータを使います。実際の割付ログを含めてください。"
							}
							msg += "\n"
							if st.Plan.MetricType == abflow.MetricBinary {
								msg += "登録した指標の条件を満たす人は1、それ以外の対象者は0です。"
							}
							msg += "値が0の人も必ず含めてください。登録条件と一致するDuckDBテーブルを確認してください。"
							if stage != abflow.AnalysisAA && st.Plan.DailyValuesRequired {
								msg += "\n日別の値（daily_values）を開始から今回の集計終了まで、24時間ごとに並べてください。日別の差は考察に使い、検定は追加しません。"
							}
							if stage == abflow.AnalysisLook1 {
								msg += "\n" + sequentialSummary(st.Plan)
							} else if stage == abflow.AnalysisLook2 && st.Plan.Sequential != nil {
								if st.Plan.IsNonInferiority() {
									msg += fmt.Sprintf("\n本分析での各比較の片側 p 値の上限は約%.6gです。これが最後の判定です。", st.Plan.Sequential.FinalAlpha)
								} else {
									msg += fmt.Sprintf("\n本分析での各比較の両側 p 値の上限は約%.6gです。これが最後の判定です。", st.Plan.Sequential.FinalAlpha)
								}
							}
							if stage != abflow.AnalysisAA && st.Plan.SalesGuardrail != nil {
								msg += "\n継続率を分析します。採用前に売上ガードレールを別途確認してください。"
							}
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
					next.clientID = q.ID
					if err = sendForm(&next, request); err != nil {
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
