// Command erd สร้าง ER Diagram แบบ Mermaid จากฐานข้อมูลจริง แผนภาพจึงตรงกับ migration เสมอ
//
//	DATABASE_URL=... go run ./cmd/erd -out ../docs/er
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

type column struct{ Schema, Table, Name, Type, Key string }

type relation struct {
	FromSchema, From, ToSchema, To string
	Optional, OneToOne             bool
	Label                          string
}

func main() {
	out := flag.String("out", "../docs/er", "output directory")
	keysOnly := flag.Bool("keys-only", false, "show only key columns")
	flag.Parse()
	if err := run(context.Background(), *out, *keysOnly); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, out string, keysOnly bool) error {
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	rows, err := conn.Query(ctx, `
		SELECT n.nspname, c.relname, a.attname, replace(format_type(a.atttypid, NULL), ' ', '_'),
		       concat_ws(',', CASE WHEN bool_or(k.contype = 'p') THEN 'PK' END, CASE WHEN bool_or(k.contype = 'f') THEN 'FK' END, CASE WHEN bool_or(k.contype = 'u' AND cardinality(k.conkey) = 1) THEN 'UK' END)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		LEFT JOIN pg_constraint k ON k.conrelid = c.oid AND a.attnum = ANY (k.conkey)
		WHERE c.relkind = 'r' AND n.nspname <> 'public' AND n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
		GROUP BY 1, 2, 3, 4, a.attnum ORDER BY 1, 2, a.attnum`)
	if err != nil {
		return err
	}
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	if err != nil {
		return err
	}

	// ไม่วาดเส้นไป iam.users เพราะเกือบทุกตารางมี created_by และจะบังความสัมพันธ์หลัก
	rows, err = conn.Query(ctx, `
		SELECT fn.nspname, f.relname, tn.nspname, t.relname,
		       (SELECT bool_or(NOT a.attnotnull) FROM pg_attribute a WHERE a.attrelid = f.oid AND a.attnum = ANY (k.conkey)),
		       EXISTS (SELECT 1 FROM pg_constraint u WHERE u.conrelid = f.oid AND u.contype IN ('p','u') AND u.conkey <@ k.conkey),
		       (SELECT string_agg(a.attname, ', ' ORDER BY a.attnum) FROM pg_attribute a WHERE a.attrelid = f.oid AND a.attnum = ANY (k.conkey))
		FROM pg_constraint k
		JOIN pg_class f ON f.oid = k.conrelid JOIN pg_namespace fn ON fn.oid = f.relnamespace
		JOIN pg_class t ON t.oid = k.confrelid JOIN pg_namespace tn ON tn.oid = t.relnamespace
		WHERE k.contype = 'f' AND (tn.nspname, t.relname) <> ('iam', 'users') OR (k.contype = 'f' AND fn.nspname = 'iam')
		ORDER BY 1, 2, 3, 4, 7`)
	if err != nil {
		return err
	}
	relations, err := pgx.CollectRows(rows, pgx.RowToStructByPos[relation])
	if err != nil {
		return err
	}

	bySchema := map[string][]column{}
	for _, c := range columns {
		bySchema[c.Schema] = append(bySchema[c.Schema], c)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, schema := range slices.Sorted(maps.Keys(bySchema)) {
		text := diagram(schema, bySchema[schema], relations, keysOnly)
		if err := os.WriteFile(filepath.Join(out, schema+".mmd"), []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func diagram(schema string, columns []column, relations []relation, keysOnly bool) string {
	var b strings.Builder
	b.WriteString("erDiagram\n")
	table := ""
	for _, c := range columns {
		if c.Table != table {
			if table != "" {
				b.WriteString("  }\n")
			}
			table = c.Table
			fmt.Fprintf(&b, "  %s {\n", table)
		}
		if !keysOnly || c.Key != "" {
			fmt.Fprintf(&b, "    %s %s %s\n", c.Type, c.Name, c.Key)
		}
	}
	b.WriteString("  }\n")
	for _, r := range relations {
		if r.FromSchema != schema {
			continue
		}
		target := r.To
		if r.ToSchema != schema {
			target = fmt.Sprintf("%q", r.ToSchema+"."+r.To)
		}
		one, many := "||", "o{"
		if r.Optional {
			one = "|o"
		}
		if r.OneToOne {
			many = "o|"
		}
		fmt.Fprintf(&b, "  %s %s--%s %s : %q\n", target, one, many, r.From, r.Label)
	}
	return b.String()
}
