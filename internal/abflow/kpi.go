package abflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	SalesKPI     = "売上（対象ユーザー1人あたり）"
	RetentionKPI = "継続率"
	PurchaseKPI  = "購入率"
	CartKPI      = "カート追加率"
	kpiCatalog   = ".team-kpis.json"
)

// KPI describes the value supplied in the per-user metric column.
type KPI struct {
	Name       string     `json:"name"`
	Definition string     `json:"definition"`
	MetricType MetricType `json:"metric_type"`
	Direction  Direction  `json:"direction"`
}

func builtInKPIs() []KPI {
	return []KPI{
		{Name: SalesKPI, Definition: "期間中の対象ユーザーごとの売上額（購入しなかったユーザーは0）", MetricType: MetricMean, Direction: DirectionHigher},
		{Name: RetentionKPI, Definition: "計画で選んだ再訪または再購入の割合", MetricType: MetricBinary, Direction: DirectionHigher},
		{Name: PurchaseKPI, Definition: "期間中に注文を確定した対象ユーザーの割合", MetricType: MetricBinary, Direction: DirectionHigher},
		{Name: CartKPI, Definition: "期間中に商品をカートに追加した対象ユーザーの割合", MetricType: MetricBinary, Direction: DirectionHigher},
	}
}

func (k KPI) Validate() error {
	if strings.TrimSpace(k.Name) == "" || strings.IndexFunc(k.Name, unicode.IsControl) >= 0 {
		return fmt.Errorf("KPIの名前を1行で入力してください")
	}
	if strings.TrimSpace(k.Definition) == "" {
		return fmt.Errorf("対象ユーザー1人分の値をどう集計するか入力してください")
	}
	if !k.MetricType.Valid() || !k.Direction.Valid() {
		return fmt.Errorf("値の種類と、どちらに変わると改善かを指定してください")
	}
	return nil
}

func (s Store) KPIs() ([]KPI, error) {
	custom, err := s.customKPIs()
	if err != nil {
		return nil, err
	}
	return append(builtInKPIs(), custom...), nil
}

func (s Store) customKPIs() ([]KPI, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, kpiCatalog))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("KPI一覧を読み込めませんでした: %w", err)
	}
	var custom []KPI
	if err := json.Unmarshal(data, &custom); err != nil {
		return nil, fmt.Errorf("KPI一覧を読み込めませんでした: %w", err)
	}
	for _, k := range custom {
		if err := k.Validate(); err != nil {
			return nil, fmt.Errorf("保存されたKPI %q を読み込めませんでした: %w", k.Name, err)
		}
	}
	return custom, nil
}

func (s Store) AddKPI(k KPI) error {
	k.Name = strings.TrimSpace(k.Name)
	k.Definition = strings.TrimSpace(k.Definition)
	if err := k.Validate(); err != nil {
		return err
	}
	path := filepath.Join(s.Dir, kpiCatalog)
	unlock, err := lockStateFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	custom, err := s.customKPIs()
	if err != nil {
		return err
	}
	for _, existing := range append(builtInKPIs(), custom...) {
		if strings.EqualFold(existing.Name, k.Name) {
			return fmt.Errorf("「%s」はすでにKPI一覧にあります", existing.Name)
		}
	}
	return saveStateFile(path, append(custom, k))
}
