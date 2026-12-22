package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"abflow/internal/abflow"
)

type registerArgs struct {
	Sample         bool   `json:"sample"`
	Goal           string `json:"goal"`
	Metric         string `json:"metric"`
	Database       string `json:"database"`
	NonInferiority bool   `json:"non_inferiority"`
}

func registerSchema() obj {
	return schema(obj{
		"sample":          obj{"type": "boolean", "description": "Use only when the user asked to try a sample"},
		"goal":            str("Experiment goal already stated by the user"),
		"metric":          str("Name of a registered KPI already stated by the user"),
		"database":        str("DuckDB path already stated by the user"),
		"non_inferiority": obj{"type": "boolean", "description": "Set true only when the user explicitly requested a non-inferiority test"},
	})
}

type registerStep int

const (
	askGoal registerStep = iota
	askMetric
	askRetention
	askNonInferiorityMargin
	chooseDatabase
	askDatabase
	chooseTables
	chooseDuration
	changeSettings
	confirmPlan
	changeStart
	confirmSample
)

const (
	otherDatabase      = "別のファイルを指定する"
	revisitAction      = "再訪する"
	repurchaseAction   = "再購入する"
	testSuperiority    = "改善を確認する（優越性検定）"
	testNonInferiority = "悪化していないことを確認する（非劣性検定）"
	compareControl     = "現行版と各変更版を比較"
	compareAll         = "すべての組み合わせを比較"
	editSettings       = "詳細設定を変更する"
	editDuration       = "期間を変更する"
	editMetric         = "主指標を変更する"
	editStart          = "開始日時を変更する"
	approvePlan        = "この内容で登録する"
	cancelPlan         = "いったんやめる"
)

type registration struct {
	step           registerStep
	draft          abflow.Draft
	nonInferiority bool
	metricHint     string
	metricChoice   string
	kpis           []abflow.KPI
	retentionEvent string
	days           abflow.DurationDays
	candidates     []abflow.Candidate
	databases      []string
	historical     []abflow.TableName
	observed       []abflow.TableName
	preMetric      map[abflow.TableName]bool
}

func (r *registration) form(step registerStep, message string, props obj, required ...string) obj {
	r.step = step
	return obj{"message": message, "requestedSchema": formSchema(props, required...)}
}

func (r *registration) start(s abflow.Store, args registerArgs) (obj, error) {
	r.metricHint = strings.TrimSpace(args.Metric)
	r.nonInferiority = args.NonInferiority
	r.draft = abflow.Draft{
		Goal:           strings.TrimSpace(args.Goal),
		Database:       strings.TrimSpace(args.Database),
		Groups:         2,
		ComparisonMode: abflow.CompareControl,
		Population:     "テーブルに含まれる対象ユーザー全員（指標が0のユーザーを含む）",
	}
	if args.Sample {
		if r.draft.Goal != "" || r.metricHint != "" || r.draft.Database != "" || args.NonInferiority {
			return nil, fmt.Errorf("サンプルの登録では、目的・指標・データ・検定方式の指定を省いてください")
		}
		return r.sampleForm(s), nil
	}
	kpis, err := s.KPIs()
	if err != nil {
		return nil, err
	}
	r.kpis = kpis
	return r.goalForm(), nil
}

const selectionSummary = "開始前に過去データで200通りの割り付けを比べ、主指標と人数の偏りが小さい候補を本番用に固定します。"

func (r *registration) sampleForm(s abflow.Store) obj {
	r.draft.Start = suggestedStart(s)
	msg := "合成データで、現行版と変更版の購入率を比べます。\n"
	msg += selectionSummary + "\n" + registrationSchedule(r.draft.Start, abflow.Duration7) + "\n" + sequentialSummary(r.draft.Plan()) + "\nこの内容で始めますか？"
	return r.form(confirmSample, msg, obj{"action": en("サンプル実験", approvePlan, cancelPlan)}, "action")
}

func (r *registration) goalForm() obj {
	if r.draft.Goal != "" {
		return r.metricForm()
	}
	testType := en("検定の種類", testSuperiority, testNonInferiority)
	testType["default"] = testSuperiority
	if r.nonInferiority {
		testType["default"] = testNonInferiority
	}
	return r.form(askGoal, "何を変えて、何が良くなれば成功ですか？ 例は「商品詳細に使い方を載せて、売上を増やしたい」です。悪化していないことを確認したい場合は、検定の種類で非劣性検定を選んでください。", obj{
		"goal":      str("試したい変更と期待する結果"),
		"test_type": testType,
	}, "goal")
}

func (r *registration) metricForm() obj {
	names := make([]string, 0, len(r.kpis))
	selected := abflow.SalesKPI
	if r.metricHint == "再訪率" || r.metricHint == "再購入率" {
		selected = abflow.RetentionKPI
	}
	for _, k := range r.kpis {
		names = append(names, k.Name)
		if strings.EqualFold(k.Name, r.metricHint) {
			selected = k.Name
		}
	}
	if r.metricChoice != "" {
		selected = r.metricChoice
	}
	choice := en("主指標", names...)
	choice["default"] = selected
	return r.form(askMetric, "実験の主指標をチームのKPI一覧から選んでください。新しい指標は「KPIを足す」と依頼して保存できます。\n目的："+r.draft.Goal, obj{"metric": choice}, "metric")
}

func (r *registration) retentionForm() obj {
	event := en("継続とみなす行動", revisitAction, repurchaseAction)
	switch r.metricHint {
	case "再訪率":
		event["default"] = revisitAction
	case "再購入率":
		event["default"] = repurchaseAction
	}
	if r.retentionEvent != "" {
		event["default"] = r.retentionEvent
	}
	decline := obj{
		"type": "number", "title": "現行版と比べて許容する売上の減少率（%）",
		"minimum": 0, "maximum": 100,
	}
	if r.draft.SalesGuardrail != nil {
		decline["default"] = r.draft.SalesGuardrail.MaxDeclinePercent
	}
	return r.form(askRetention, "実験開始時に割り付けた対象者が、選んだ実験期間内に継続した割合を測ります。売上（対象ユーザー1人あたり）は採用前に別途確認します。", obj{
		"event": event, "max_sales_decline_percent": decline,
	}, "event", "max_sales_decline_percent")
}

func (r *registration) nonInferiorityMarginForm(message string) obj {
	title := "許容する悪化幅（指標と同じ単位）"
	unitNote := "指標と同じ単位で入力してください。"
	if r.draft.MetricType == abflow.MetricBinary {
		title = "許容する悪化幅（ポイント。1%低下まで許容なら1）"
		unitNote = "割合の指標では、相対変化ではなくポイント（絶対差、例: 22%→17% なら 5）で入力してください。"
	}
	if message == "" {
		message = fmt.Sprintf("指標「%s」について、変更版が現行版と比べてどの程度まで悪化しても許容するか（非劣性マージン）を入力してください。%s\n片側有意水準5%%（2回の判定を通じて合計5%%）で非劣性を検定します。誤って非劣性と判定する確率（第1種の過誤）は片側2.5%%ではなく合計5%%となり、報告書の両側信頼区間は各比較の片側有意水準 α に対応する (1 − 2α) 水準（2群・本分析で約91.5%%相当）で表示します。", r.draft.Metric, unitNote)
	}
	prop := obj{"type": "number", "title": title, "minimum": 0}
	if r.draft.MetricType == abflow.MetricBinary {
		prop["maximum"] = 100
	}
	return r.form(askNonInferiorityMargin, message, obj{
		"non_inferiority_margin": prop,
	}, "non_inferiority_margin")
}

func (r *registration) databaseForm(s abflow.Store) (obj, error) {
	if r.draft.Database == "" {
		r.draft.Database = os.Getenv("ABFLOW_DATABASE")
	}
	if r.draft.Database != "" {
		return r.selectDatabase(s, r.draft.Database)
	}
	r.databases, _ = filepath.Glob("*.duckdb")
	if len(r.databases) == 1 {
		return r.selectDatabase(s, r.databases[0])
	}
	if len(r.databases) == 0 {
		return r.databasePathForm("結果を読み取る DuckDB ファイルを指定してください。"), nil
	}
	values := append(slices.Clone(r.databases), otherDatabase)
	return r.form(chooseDatabase, "候補が複数あります。どのファイルを使いますか？", obj{
		"database": en("DuckDB ファイル", values...),
	}, "database"), nil
}

func (r *registration) databasePathForm(message string) obj {
	return r.form(askDatabase, message, obj{"database": str("DuckDB ファイルのパス")}, "database")
}

func (r *registration) selectDatabase(s abflow.Store, name string) (obj, error) {
	if strings.TrimSpace(name) == "" {
		return r.databasePathForm("DuckDB ファイルのパスを入力してください。"), nil
	}
	path, err := filepath.Abs(strings.TrimSpace(name))
	if err != nil {
		return r.databasePathForm("ファイルの場所を特定できませんでした。DuckDB ファイルの絶対パスを入力してください。"), nil
	}
	r.draft.Database = path
	return r.tableForm(s)
}

func (r *registration) tableForm(s abflow.Store) (obj, error) {
	var err error
	r.historical, r.observed, r.preMetric, err = s.SnapshotTables(r.draft.Database)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("DuckDB CLI（duckdb）が見つかりません。ファイルのパスを再入力する必要はありません。MCP サーバーの実行環境で duckdb のインストールと PATH の設定を確認してから、登録をやり直してください。")
		}
		if e, ok := errors.AsType[*os.PathError](err); ok && e.Path == r.draft.Database && errors.Is(e, os.ErrNotExist) {
			return r.databasePathForm("指定されたファイルが見つかりません。保存先とファイル名を確認し、DuckDB ファイルのパスを入力してください。\n" + r.draft.Database), nil
		}
		return r.databasePathForm("テーブル情報を読み取れませんでした。ファイルが DuckDB 形式か、MCP サーバーに読み取り権限があるかを確認し、ファイルを指定し直してください。\n" + r.draft.Database), nil
	}
	if len(r.historical) == 0 || len(r.observed) == 0 {
		return r.databasePathForm("事前データと実験データのテーブルがそろった DuckDB ファイルを指定してください。\n" + r.draft.Database), nil
	}
	props := obj{}
	var required []string
	for _, input := range []struct {
		key, title string
		tables     []abflow.TableName
		selected   *abflow.TableName
	}{
		{"historical", "事前データ", r.historical, &r.draft.HistoricalTable},
		{"observed", "実験データ", r.observed, &r.draft.ObservedTable},
	} {
		*input.selected = ""
		if len(input.tables) == 1 {
			*input.selected = input.tables[0]
			continue
		}
		var values []string
		for _, table := range input.tables {
			values = append(values, table.String())
		}
		props[input.key] = en(input.title, values...)
		required = append(required, input.key)
	}
	if len(required) == 0 {
		return r.readHistory(s)
	}
	return r.form(chooseTables, "指標「"+r.draft.Metric+"」に対応するテーブルを選んでください。", props, required...), nil
}

func (r *registration) readHistory(s abflow.Store) (obj, error) {
	var err error
	r.draft.HistoricalEnd, err = s.LatestHistoricalEnd(r.draft.Database, r.draft.HistoricalTable)
	if err != nil {
		return nil, err
	}
	salt, err := abflow.NewSalt()
	if err != nil {
		return nil, err
	}
	r.draft.ID = abflow.ExperimentID("ab-" + string(salt))
	return r.estimate(s)
}

func (r *registration) hasPreMetric() bool {
	return r.preMetric[r.draft.HistoricalTable] && r.preMetric[r.draft.ObservedTable]
}

func (r *registration) estimate(s abflow.Store) (obj, error) {
	draft := r.draft
	draft.Start = time.Time{}
	candidates, err := s.AutoCandidates(draft, r.hasPreMetric())
	if err != nil {
		return nil, err
	}
	r.candidates = candidates
	return r.durationForm(), nil
}

func durationLabel(days abflow.DurationDays) string { return fmt.Sprintf("%d日", days) }

func durationSampleSize(c abflow.Candidate, target float64) string {
	// The candidate MDE already includes the two smallest groups, variance
	// adjustment and final boundary. With fixed shares, MDE scales as 1/sqrt(N).
	ratio := c.MDE / target
	n := float64(c.HistoricalN) * (ratio * ratio)
	required := "は見積もれません"
	if n >= 1 && n < float64(math.MaxInt) {
		required = fmt.Sprintf("は約%.0f人", math.Ceil(n))
	}
	return fmt.Sprintf(" ／ 見込み人数は合計%d人、必要人数%s", c.HistoricalN, required)
}

func (r *registration) durationHistory(c abflow.Candidate) string {
	var metric string
	if r.draft.MetricType == abflow.MetricBinary {
		metric = fmt.Sprintf("%sは%.5g%%", r.metricChoice, c.Mean*100)
	} else {
		metric = fmt.Sprintf("%sの平均は%.5g", r.metricChoice, c.Mean)
	}
	return fmt.Sprintf("（事前データの対象者は合計%d人、%s）", c.HistoricalN, metric)
}

func (r *registration) durationForm() obj {
	p := r.draft.Plan()
	msg := ""
	if r.draft.SalesGuardrail != nil {
		msg += "\nここで選ぶ期間が継続率の最終観測期間です。早期終了した場合、結果は中間判定までの継続率です。"
	}
	targetEffect := p.TargetMDE
	if p.IsNonInferiority() {
		targetEffect = p.NonInferiorityMargin
		msg += " 許容する悪化幅（非劣性マージン）は" + p.MetricType.FormatPlanningEffect(p.NonInferiorityMargin) + "です。"
	} else if p.TargetMDE > 0 {
		msg += " 希望する差は" + p.MetricType.FormatPlanningEffect(p.TargetMDE) + "です。"
	}
	hasAdjusted := false
	var values []string
	var recommended string
	for _, c := range r.candidates {
		label := durationLabel(c.Days)
		history := r.durationHistory(c)
		if err := p.CheckDuration(c); err != nil {
			msg += "\n" + label + "間は選べません" + history + "。" + err.Error()
			continue
		}
		values = append(values, label)
		if recommended == "" && (targetEffect == 0 || c.MDE <= targetEffect) {
			recommended = label
		}
		if p.IsNonInferiority() {
			msg += "\n" + label + "間なら約" + p.MetricType.FormatPlanningEffect(c.MDE) + "の許容悪化幅" + history
		} else {
			msg += "\n" + label + "間なら約" + p.MetricType.FormatPlanningEffect(c.MDE) + "の差" + history
		}
		if r.draft.MetricType == abflow.MetricMean && c.Mean > 0 && c.Relative != nil {
			msg += fmt.Sprintf(" ／ 事前平均比 約%.3g%%", *c.Relative)
		}
		if c.CUPEDVarianceReduction != nil {
			hasAdjusted = true
			msg += fmt.Sprintf(" ／ CUPEDを自動適用。事前データでの分散低減率 %.3g%%", *c.CUPEDVarianceReduction)
		} else if r.hasPreMetric() {
			msg += " ／ 事前指標で調整できないためCUPEDなし"
		}
		if targetEffect > 0 {
			msg += durationSampleSize(c, targetEffect)
			if c.MDE > targetEffect {
				if p.IsNonInferiority() {
					msg += "。設定した許容悪化幅で非劣性を確認するには人数が足りない見込みです。"
				} else {
					msg += "。希望する差を見つけるには人数が足りない見込みです。"
				}
			}
		}
	}
	if len(values) == 0 {
		msg = "選べる期間がありません。グループ数や主指標を見直すか、事前データを増やしてからやり直してください。" + msg
		values = append(values, editMetric, cancelPlan)
	} else {
		intro := "過去と同じくらいのデータが集まる場合に、本分析の基準で約8割の確率で見つかる差の目安です。早期終了はこの見積もりに含みません。"
		if p.IsNonInferiority() {
			intro = "過去と同じくらいのデータが集まり、変更版と現行版に差がない場合に、本分析の基準で約8割の確率で非劣性を確認できる許容悪化幅の目安です。早期終了はこの見積もりに含みません。"
		}
		if !hasAdjusted && r.draft.MetricType == abflow.MetricBinary {
			intro += "対象人数が同じ場合、割合が50%に近いほど小さな差を見つけにくくなります。"
		}
		if targetEffect > 0 {
			intro += "必要人数は、割付比率と指標のばらつきが同じ場合の全グループの合計です。各グループの最低人数などの条件は別に確認します。"
		}
		msg = intro + "期間を選んでください。" + msg
	}
	msg += "\n対象ユーザーと除外条件は「" + editSettings + "」で指定できます。現在の条件は「" + r.draft.Population + "」です。"
	msg += "\nこの条件は計画に記録されます。事前データと実験データのテーブルを自動で絞り込みません。条件に合うデータをご用意ください。"
	props := en("実験期間", append(values, editSettings)...)
	if recommended != "" {
		props["default"] = recommended
	}
	return r.form(chooseDuration, msg, obj{"duration": props}, "duration")
}

func (r *registration) settingsForm() obj {
	target := r.draft.TargetMDE
	title := "見つけたい差（指定がある場合のみ）"
	margin := r.draft.NonInferiorityMargin
	marginTitle := "許容する悪化幅（非劣性検定を行う場合のみ）"
	if r.draft.MetricType == abflow.MetricBinary {
		title = "見つけたい差（ポイント。10%から11%なら1）"
		target *= 100
		marginTitle = "許容する悪化幅（ポイント。非劣性検定で1%低下まで許容なら1）"
		margin *= 100
	}
	comparison := compareControl
	if r.draft.ComparisonMode == abflow.CompareAll {
		comparison = compareAll
	}
	return r.form(changeSettings, "変更したい項目があれば入力してください。", obj{
		"population":             obj{"type": "string", "title": "対象ユーザーと除外条件", "default": r.draft.Population},
		"groups":                 obj{"type": "integer", "title": "グループ数（現行版を含む）", "minimum": 2, "maximum": abflow.Buckets, "default": r.draft.Groups},
		"comparison":             obj{"type": "string", "title": "比べるグループ", "enum": []string{compareControl, compareAll}, "default": comparison},
		"target":                 obj{"type": "number", "title": title, "minimum": 0, "default": target, "description": "指定しない場合は0"},
		"non_inferiority_margin": obj{"type": "number", "title": marginTitle, "minimum": 0, "default": margin, "description": "通常の優越性検定では0"},
	})
}

func suggestedStart(s abflow.Store) time.Time {
	return s.NowUTC().Add(24 * time.Hour).Truncate(time.Minute)
}

func registrationSchedule(start time.Time, days abflow.DurationDays) string {
	p := abflow.Plan{Start: start, Look1Days: days.Look1Days(), Look2Days: days}
	return fmt.Sprintf("実験期間：最長%d日間\n開始：%s\n中間判定：%sから（開始の%d日後）\n本分析（継続時のみ）：%sから（開始の%d日後）",
		days, abflow.DisplayTime(start),
		abflow.DisplayTime(p.Cut(abflow.Look1)), p.Look1Days,
		abflow.DisplayTime(p.Cut(abflow.Look2)), p.Look2Days)
}

func sequentialSummary(p abflow.Plan) string {
	d := p.Sequential
	if d == nil {
		return "登録時の計画に従い、中間判定後も本分析まで継続します。"
	}
	if p.IsNonInferiority() {
		condition := "中間で非劣性が有意なら"
		if p.Groups > 2 {
			condition = "中間で現行版との全比較で非劣性が有意なら"
		}
		return fmt.Sprintf("%s（全体で片側5%%、比較は%d通り）。\n各比較の片側 p 値の上限は中間で約%.6g、本分析で約%.6gです。\n%s、主指標の検定を早期終了します。それ以外は本分析へ進みます。",
			d.Label(), p.Pairs(), d.InterimAlpha, d.FinalAlpha, condition)
	}
	condition := "中間で改善または悪化が有意なら"
	if p.Groups > 2 {
		if p.ComparisonMode == abflow.CompareAll {
			condition = "中間で他の全グループに有意に勝るグループがあれば"
		} else {
			condition = "中間で現行版との全比較が有意なら"
		}
	}
	return fmt.Sprintf("%s（全体で両側5%%、比較は%d通り）。\n各比較の p 値の上限は中間で約%.6g、本分析で約%.6gです。\n%s、主指標の検定を早期終了します。それ以外は本分析へ進みます。",
		d.Label(), p.Pairs(), d.InterimAlpha, d.FinalAlpha, condition)
}

func (r *registration) planForm() obj {
	p := r.draft.Plan()
	comparison := compareControl
	if p.ComparisonMode == abflow.CompareAll {
		comparison = compareAll
	}
	msg := fmt.Sprintf("この内容で登録しますか？\n目的：%s\n主指標：%s（%s）\n対象：%s\n比較：%dグループ。%s\n%s\nデータ：%s\n事前：%s（%s時点）／実験：%s",
		p.Goal, p.Metric, directionLabel(p.Direction), p.Population, p.Groups, comparison,
		registrationSchedule(p.Start, r.days), p.Database, p.HistoricalTable, abflow.DisplayTime(p.HistoricalEnd), p.ObservedTable)
	assignment := selectionSummary
	if p.UseCUPED {
		assignment = "過去データで200通りの割り付けを比べ、人数とCUPEDの共変量（pre_metric）の偏りが小さい候補を固定します。過去と本番で同じ利用者には同じ開始前の値を使ってください。"
	}
	msg += "\n" + assignment + "\n" + sequentialSummary(p)
	msg += "\n日別の差の確認には、実験データに開始から24時間ごとの値（daily_values）が必要です。割付前は NULL、割付後の未発生は 0 とします。"
	if p.SalesGuardrail != nil {
		msg += fmt.Sprintf("\n売上ガードレール：対象ユーザー1人あたりの売上の減少が、現行版比で%g%%以内かを採用前に別途確認します。この判定では継続率を分析します。", p.SalesGuardrail.MaxDeclinePercent)
	}
	if p.UseCUPED {
		msg += "\nCUPEDを自動適用します。"
	} else if r.hasPreMetric() {
		msg += "\nこの期間は事前指標に欠損や数値の問題があるか、指標または調整後の値にばらつきがないため、CUPEDを使いません。"
	} else {
		msg += "\n事前データと実験データの両方に pre_metric 列がそろっていないため、CUPEDを使いません。"
	}
	if p.IsNonInferiority() {
		msg += "\n検定：非劣性検定（許容する悪化幅：" + p.MetricType.FormatPlanningEffect(p.NonInferiorityMargin) + "）"
		msg += "\n誤って非劣性と判定する確率（第1種の過誤）は片側2.5%ではなく合計5%です。報告書の両側信頼区間は各比較の片側有意水準 α に対応する (1 − 2α) 水準（2群・本分析で約91.5%相当）で表示します。"
	}
	if p.TargetMDE > 0 {
		msg += "\n見つけたい差：" + p.MetricType.FormatPlanningEffect(p.TargetMDE)
	}
	return r.form(confirmPlan, msg, obj{
		"action": en("計画の確認", approvePlan, editMetric, editDuration, editStart, cancelPlan),
	}, "action")
}

func (r *registration) startForm(message string) obj {
	return r.form(changeStart, message, obj{
		"start": str("開始日時（年月日 時:分）"),
	}, "start")
}

func (r *registration) advance(s abflow.Store, content json.RawMessage) (obj, any, error) {
	if r.step == confirmSample || r.step == confirmPlan {
		return r.decide(s, content)
	}
	next, err := r.collect(s, content)
	return next, nil, err
}

func (r *registration) collect(s abflow.Store, content json.RawMessage) (obj, error) {
	switch r.step {
	case askGoal:
		var a struct {
			Goal     string
			TestType string `json:"test_type"`
		}
		if err := strict(content, &a); err != nil {
			return nil, err
		}
		switch a.TestType {
		case "":
		case testSuperiority:
			r.nonInferiority = false
		case testNonInferiority:
			r.nonInferiority = true
		default:
			return nil, fmt.Errorf("検定の種類を選んでください")
		}
		r.draft.Goal = strings.TrimSpace(a.Goal)
		return r.goalForm(), nil
	case askMetric:
		return r.setMetric(s, content)
	case askRetention:
		return r.setRetention(s, content)
	case askNonInferiorityMargin:
		return r.setNonInferiorityMargin(s, content)
	case chooseDatabase, askDatabase:
		var a struct{ Database string }
		if err := strict(content, &a); err != nil {
			return nil, err
		}
		if r.step == chooseDatabase {
			if a.Database == otherDatabase {
				return r.databasePathForm("使う DuckDB ファイルを指定してください。"), nil
			}
			if !slices.Contains(r.databases, a.Database) {
				return nil, fmt.Errorf("候補のファイルを選んでください")
			}
		}
		return r.selectDatabase(s, a.Database)
	case chooseTables:
		var a struct{ Historical, Observed abflow.TableName }
		if err := strict(content, &a); err != nil {
			return nil, err
		}
		if len(r.historical) > 1 && slices.Contains(r.historical, a.Historical) {
			r.draft.HistoricalTable = a.Historical
		}
		if len(r.observed) > 1 && slices.Contains(r.observed, a.Observed) {
			r.draft.ObservedTable = a.Observed
		}
		if r.draft.HistoricalTable == "" || r.draft.ObservedTable == "" || r.draft.HistoricalTable == r.draft.ObservedTable {
			return nil, fmt.Errorf("事前データと実験データに異なるテーブルを選んでください")
		}
		return r.readHistory(s)
	case chooseDuration:
		var a struct{ Duration string }
		if err := strict(content, &a); err != nil {
			return nil, err
		}
		switch a.Duration {
		case editSettings:
			return r.settingsForm(), nil
		case editMetric:
			return r.metricForm(), nil
		case cancelPlan:
			return nil, fmt.Errorf("実験計画は登録されませんでした")
		}
		for _, c := range r.candidates {
			if a.Duration == durationLabel(c.Days) && r.draft.Plan().CheckDuration(c) == nil {
				r.days = c.Days
				r.draft.UseCUPED = c.CUPEDVarianceReduction != nil
				if !r.draft.Start.After(s.NowUTC()) {
					r.draft.Start = suggestedStart(s)
				}
				return r.planForm(), nil
			}
		}
		return nil, fmt.Errorf("選択できる実験期間を選んでください")
	case changeSettings:
		return r.setSettings(s, content)
	case changeStart:
		var a struct{ Start string }
		if err := strict(content, &a); err != nil {
			return nil, err
		}
		start, err := time.Parse(time.RFC3339, a.Start)
		if err != nil {
			start, err = time.ParseInLocation("2006-01-02 15:04", a.Start, time.Local)
		}
		if err != nil || !start.After(s.NowUTC()) {
			return r.startForm("未来の開始日時を入力してください。入力例は " + suggestedStart(s).Local().Format("2006-01-02 15:04") + " です。"), nil
		}
		r.draft.Start = start
		return r.planForm(), nil
	}
	return nil, fmt.Errorf("登録の途中状態を読み取れませんでした")
}

func (r *registration) setMetric(s abflow.Store, content json.RawMessage) (obj, error) {
	var a struct{ Metric string }
	if err := strict(content, &a); err != nil {
		return nil, err
	}
	for _, k := range r.kpis {
		if k.Name != a.Metric {
			continue
		}
		if k.Name == abflow.RetentionKPI {
			return r.retentionForm(), nil
		}
		r.changeMetric(k.Name)
		r.draft.Metric = fmt.Sprintf("%s（%s）", k.Name, k.Definition)
		r.draft.MetricType = k.MetricType
		r.draft.Direction = k.Direction
		r.retentionEvent = ""
		r.draft.SalesGuardrail = nil
		if r.nonInferiority && r.draft.NonInferiorityMargin == 0 {
			return r.nonInferiorityMarginForm(""), nil
		}
		return r.databaseForm(s)
	}
	next := r.metricForm()
	next["message"] = "KPI一覧から主指標を選んでください。「KPIを足す」と依頼すると新しい指標を保存できます。"
	return next, nil
}

func (r *registration) changeMetric(choice string) {
	if r.metricChoice != choice {
		r.draft.TargetMDE = 0
		r.draft.NonInferiorityMargin = 0
		r.draft.UseCUPED = false
	}
	r.metricChoice = choice
}

func (r *registration) setRetention(s abflow.Store, content json.RawMessage) (obj, error) {
	var a struct {
		Event           string
		MaxSalesDecline *float64 `json:"max_sales_decline_percent"`
	}
	if err := strict(content, &a); err != nil {
		return nil, err
	}
	var metric string
	switch a.Event {
	case revisitAction:
		metric = "継続率（開始時に割り付けた対象者のうち、割付後に別の訪問で再訪した割合）"
	case repurchaseAction:
		metric = "継続率（開始時に割り付けた購入経験者のうち、割付後に再購入した割合）"
	default:
		return r.retentionForm(), nil
	}
	if a.MaxSalesDecline == nil || *a.MaxSalesDecline < 0 || *a.MaxSalesDecline > 100 {
		next := r.retentionForm()
		next["message"] = "現行版と比べて許容する売上の減少率を0〜100%で入力してください。減少を許容しない場合は0を入力します。"
		return next, nil
	}
	if r.retentionEvent != a.Event {
		r.draft.TargetMDE = 0
		r.draft.NonInferiorityMargin = 0
		r.draft.UseCUPED = false
	}
	r.changeMetric(abflow.RetentionKPI)
	r.draft.Direction = abflow.DirectionHigher
	r.retentionEvent = a.Event
	r.draft.Metric = metric
	r.draft.MetricType = abflow.MetricBinary
	r.draft.SalesGuardrail = &abflow.SalesGuardrail{MaxDeclinePercent: *a.MaxSalesDecline}
	if r.nonInferiority && r.draft.NonInferiorityMargin == 0 {
		return r.nonInferiorityMarginForm(""), nil
	}
	return r.databaseForm(s)
}

func (r *registration) setNonInferiorityMargin(s abflow.Store, content json.RawMessage) (obj, error) {
	var a struct {
		NonInferiorityMargin *float64 `json:"non_inferiority_margin"`
	}
	if err := strict(content, &a); err != nil {
		return nil, err
	}
	if a.NonInferiorityMargin == nil || math.IsNaN(*a.NonInferiorityMargin) || math.IsInf(*a.NonInferiorityMargin, 0) || *a.NonInferiorityMargin <= 0 {
		return r.nonInferiorityMarginForm("許容する悪化幅は 0 より大きい数値を入力してください。"), nil
	}
	margin := *a.NonInferiorityMargin
	if r.draft.MetricType == abflow.MetricBinary {
		if margin >= 100 {
			return r.nonInferiorityMarginForm("割合の指標では、許容する悪化幅を100ポイント未満で入力してください。"), nil
		}
		margin /= 100
	}
	r.draft.NonInferiorityMargin = margin
	return r.databaseForm(s)
}

func (r *registration) setSettings(s abflow.Store, content json.RawMessage) (obj, error) {
	var a struct {
		Population           string
		Groups               *int
		Comparison           string
		Target               *float64
		NonInferiorityMargin *float64 `json:"non_inferiority_margin"`
	}
	if err := strict(content, &a); err != nil {
		return nil, err
	}
	before := r.draft
	if population := strings.TrimSpace(a.Population); population != "" {
		r.draft.Population = population
	}
	if a.Groups != nil {
		r.draft.Groups = *a.Groups
	}
	switch a.Comparison {
	case "":
	case compareControl:
		r.draft.ComparisonMode = abflow.CompareControl
	case compareAll:
		r.draft.ComparisonMode = abflow.CompareAll
	default:
		return nil, fmt.Errorf("比較方法を選んでください")
	}

	if a.Target != nil {
		r.draft.TargetMDE = *a.Target
		if r.draft.MetricType == abflow.MetricBinary {
			r.draft.TargetMDE /= 100
		}
	}
	if a.NonInferiorityMargin != nil {
		r.draft.NonInferiorityMargin = *a.NonInferiorityMargin
		if r.draft.MetricType == abflow.MetricBinary {
			r.draft.NonInferiorityMargin /= 100
		}
		r.nonInferiority = r.draft.NonInferiorityMargin > 0
	}
	if r.draft.NonInferiorityMargin > 0 {
		if r.draft.ComparisonMode != abflow.CompareControl {
			r.draft = before
			next := r.settingsForm()
			next["message"] = "非劣性検定では「現行版と各変更版を比較」を選んでください。"
			return next, nil
		}
		if r.draft.MetricType == abflow.MetricBinary && r.draft.NonInferiorityMargin >= 1 {
			r.draft = before
			next := r.settingsForm()
			next["message"] = "割合の指標では、許容する悪化幅を100ポイント未満で入力してください。"
			return next, nil
		}
	}
	next, err := r.estimate(s)
	if err != nil {
		r.draft = before
		next = r.settingsForm()
		next["message"] = "この設定では見積もれませんでした。グループ数、比較方法、開始前の指標列を確認してください。"
	}
	return next, nil
}

func (r *registration) decide(s abflow.Store, content json.RawMessage) (obj, any, error) {
	var a struct{ Action string }
	if err := strict(content, &a); err != nil {
		return nil, nil, err
	}
	if a.Action == cancelPlan {
		return nil, nil, fmt.Errorf("実験計画は登録されませんでした")
	}
	if r.step == confirmSample {
		if a.Action != approvePlan {
			return nil, nil, fmt.Errorf("サンプルの登録に同意してください")
		}
		st, err := s.RegisterSample(r.draft.Start)
		return nil, st, err
	}
	switch a.Action {
	case editMetric:
		return r.metricForm(), nil, nil
	case editDuration:
		return r.durationForm(), nil, nil
	case editStart:
		return r.startForm("開始日時を入力してください。入力例は " + r.draft.Start.Local().Format("2006-01-02 15:04") + " です。"), nil, nil
	case approvePlan:
		if !r.draft.Start.After(s.NowUTC()) {
			return r.startForm("記載の開始時刻を過ぎました。未来の開始日時を入力してください。"), nil, nil
		}
		st, err := s.RegisterDraft(r.draft, r.candidates, r.days, true)
		return nil, st, err
	default:
		return nil, nil, fmt.Errorf("計画の確認方法を選んでください")
	}
}
