package lang

import (
	"slices"
	"strings"
	"text/scanner"
)

func (ir *FileIR) DeduplicateSurface() {
	slices.Sort(ir.Routes)
	ir.Routes = slices.Compact(ir.Routes)
	slices.Sort(ir.Tables)
	ir.Tables = slices.Compact(ir.Tables)
}

// CollectTables inspects SQL statement headers in an AST string literal. Keep
// comments and quoted SQL data out of the token stream used for matching DDL.
func (ir *FileIR) CollectTables(sql string) {
	if len(sql) < len("CREATE TABLE x(") || !strings.Contains(strings.ToUpper(sql), "CREATE") {
		return
	}
	var s scanner.Scanner
	s.Init(strings.NewReader(sql))
	s.Error = func(*scanner.Scanner, string) {} // SQL single-quoted strings aren't Go rune literals.
	var head []string
	for tok := s.Scan(); ; tok = s.Scan() {
		if tok == '-' && s.Peek() == '-' {
			for ch := s.Next(); ch != '\n' && ch != scanner.EOF; ch = s.Next() {
			}
			continue
		}
		if tok == ';' || tok == scanner.EOF {
			if name := createTableName(head); name != "" {
				ir.Tables = append(ir.Tables, name)
			}
			if tok == scanner.EOF {
				return
			}
			head = head[:0]
		} else if len(head) < 12 { // CREATE [TEMP] TABLE [IF NOT EXISTS] [schema.] [name] (
			head = append(head, strings.ToLower(s.TokenText()))
		}
	}
}

func createTableName(head []string) string {
	if len(head) < 4 || head[0] != "create" {
		return ""
	}
	head = head[1:]
	switch head[0] {
	case "temp", "temporary", "virtual":
		head = head[1:]
	}
	if head[0] != "table" {
		return ""
	}
	head = head[1:]
	if len(head) >= 3 && head[0] == "if" && head[1] == "not" && head[2] == "exists" {
		head = head[3:]
	}
	if len(head) < 2 {
		return ""
	}
	var schema string
	if len(head) >= 4 && head[1] == "." {
		schema, head = strings.Trim(head[0], "\"`'")+".", head[2:]
	}
	name, rest := strings.Trim(head[0], "\"`'"), head[1:]
	if len(head) >= 4 && head[0] == "[" && head[2] == "]" {
		name, rest = head[1], head[3:]
	}
	if name == "" || strings.Contains(schema+name, "${") {
		return ""
	}
	if rest[0] == "(" || rest[0] == "using" || rest[0] == "as" {
		return schema + name
	}
	return ""
}
