package abflow

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"time"
)

// SnapshotTables finds the tables with columns required for each analysis stage.
func (s Store) SnapshotTables(database string) (historical, observed []TableName, err error) {
	b, err := s.query(database, `
SELECT table_schema, table_name,
       CAST(count(*) FILTER (WHERE lower(column_name) = 'actual_group') AS INTEGER) AS has_group
FROM information_schema.columns
WHERE table_catalog = current_database()
  AND lower(column_name) IN ('duration_days', 'cutoff_at', 'user_id', 'metric', 'actual_group')
GROUP BY table_schema, table_name
HAVING count(DISTINCT lower(column_name)) FILTER (WHERE lower(column_name) <> 'actual_group') = 4
ORDER BY table_schema, table_name`)
	if err != nil {
		return nil, nil, err
	}
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		return nil, nil, err
	}
	if len(rows) == 0 || len(rows[0]) != 3 {
		return nil, nil, fmt.Errorf("DuckDB のテーブル情報を読み取れませんでした")
	}
	for _, row := range rows[1:] {
		name, err := ParseTableName(row[0] + "." + row[1])
		if err != nil {
			continue
		}
		if row[2] == "1" {
			observed = append(observed, name)
		} else {
			historical = append(historical, name)
		}
	}
	if len(historical) == 0 && len(observed) > 1 {
		historical = observed
	}
	return historical, observed, nil
}

// LatestHistoricalEnd finds the newest completed cutoff shared by all durations.
func (s Store) LatestHistoricalEnd(database string, table TableName) (time.Time, error) {
	source, err := table.Quoted()
	if err != nil {
		return time.Time{}, err
	}
	q := fmt.Sprintf(`SELECT epoch_us(max(cutoff_at)) AS cutoff_us FROM (
		SELECT cutoff_at FROM %s
		WHERE duration_days IN (7, 14, 21) AND cutoff_at <= TIMESTAMPTZ '%s'
		GROUP BY cutoff_at HAVING count(DISTINCT duration_days) = 3
	)`, source, s.NowUTC().Format(time.RFC3339Nano))
	b, err := s.query(database, q)
	if err != nil {
		return time.Time{}, err
	}
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil || len(rows) != 2 || len(rows[1]) != 1 {
		return time.Time{}, fmt.Errorf("7日・14日・21日分がそろった事前集計が見つかりませんでした")
	}
	micros, err := strconv.ParseInt(rows[1][0], 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("7日・14日・21日分がそろった事前集計が見つかりませんでした")
	}
	return time.UnixMicro(micros).UTC(), nil
}
