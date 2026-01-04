package plan

import (
	"fmt"
	"strings"

	"github.com/pgschema/pgschema/internal/diff"
	"github.com/pgschema/pgschema/ir"
)

// RewriteStep represents a single step in a rewrite operation
type RewriteStep struct {
	SQL                 string     `json:"sql,omitempty"`
	CanRunInTransaction bool       `json:"can_run_in_transaction"`
	Directive           *Directive `json:"directive,omitempty"`
}

// generateRewrite generates rewrite steps for a diff if online operations are enabled
func generateRewrite(d diff.Diff, newlyCreatedTables map[string]bool, newlyCreatedMaterializedViews map[string]bool) []RewriteStep {
	// Dispatch to specific rewrite generators based on diff type and source
	switch d.Type {
	case diff.DiffTypeTableIndex:
		switch d.Operation {
		case diff.DiffOperationCreate:
			if index, ok := d.Source.(*ir.Index); ok {
				// Skip rewrite for indexes on newly created tables
				tableKey := index.Schema + "." + index.Table
				if newlyCreatedTables[tableKey] {
					return nil // No rewrite needed for indexes on new tables
				}
				return generateIndexRewrite(index)
			}
		case diff.DiffOperationAlter:
			// For index changes, the source might be an IndexDiff or could be an Index for replacement
			if indexDiff, ok := d.Source.(*diff.IndexDiff); ok {
				return generateIndexChangeRewrite(indexDiff)
			} else if index, ok := d.Source.(*ir.Index); ok {
				// This handles index replacements where the source is the new index
				return generateIndexChangeRewriteFromIndex(index)
			}
		}
	case diff.DiffTypeMaterializedViewIndex:
		switch d.Operation {
		case diff.DiffOperationCreate:
			if index, ok := d.Source.(*ir.Index); ok {
				// Skip rewrite for indexes on newly created materialized views
				mvKey := index.Schema + "." + index.Table
				if newlyCreatedMaterializedViews[mvKey] {
					return nil // No rewrite needed for indexes on new materialized views
				}
				return generateIndexRewrite(index)
			}
		case diff.DiffOperationAlter:
			// For index changes, handle similarly to table indexes
			if indexDiff, ok := d.Source.(*diff.IndexDiff); ok {
				return generateIndexChangeRewrite(indexDiff)
			} else if index, ok := d.Source.(*ir.Index); ok {
				// This handles index replacements where the source is the new index
				return generateIndexChangeRewriteFromIndex(index)
			}
		}
	case diff.DiffTypeTableConstraint:
		if d.Operation == diff.DiffOperationCreate {
			if constraint, ok := d.Source.(*ir.Constraint); ok {
				// Skip rewrite for constraints on newly created tables
				tableKey := constraint.Schema + "." + constraint.Table
				if newlyCreatedTables[tableKey] {
					return nil // No rewrite needed for constraints on new tables
				}
				switch constraint.Type {
				case ir.ConstraintTypeCheck:
					return generateConstraintRewrite(constraint)
				case ir.ConstraintTypeForeignKey:
					return generateForeignKeyRewrite(constraint)
				}
			}
		}
	case diff.DiffTypeTableColumn:
		if d.Operation == diff.DiffOperationAlter {
			if columnDiff, ok := d.Source.(*diff.ColumnDiff); ok {
				// Check if this is a NOT NULL addition
				if columnDiff.Old.IsNullable && !columnDiff.New.IsNullable {
					return generateColumnNotNullRewrite(columnDiff, d.Path)
				}
			}
		}
	}

	return nil
}

// generateIndexRewrite generates rewrite steps for CREATE INDEX operations
func generateIndexRewrite(index *ir.Index) []RewriteStep {
	// Generate concurrent SQL
	concurrentSQL := generateIndexSQL(index, true) // With CONCURRENTLY
	waitSQL := generateIndexWaitQueryWithName(index.Name)

	return []RewriteStep{
		{
			SQL:                 concurrentSQL,
			CanRunInTransaction: false, // CONCURRENTLY cannot run in transaction
		},
		{
			SQL:                 waitSQL,
			CanRunInTransaction: true,
			Directive: &Directive{
				Type:    DirectiveTypeWait,
				Message: fmt.Sprintf("Creating index %s", index.Name),
			},
		},
	}
}

// generateIndexChangeRewriteFromIndex generates rewrite steps for index replacement when source is new index
func generateIndexChangeRewriteFromIndex(index *ir.Index) []RewriteStep {
	// For index replacements, we need to create new index, wait, drop old, rename
	tempIndexName := index.Name + "_pgschema_new"

	// Create temporary index with new definition
	tempIndex := *index
	tempIndex.Name = tempIndexName
	concurrentSQL := generateIndexSQL(&tempIndex, true)
	waitSQL := generateIndexWaitQueryWithName(tempIndexName)

	// Drop old index and rename new one
	dropSQL := fmt.Sprintf("DROP INDEX %s;", ir.QuoteIdentifier(index.Name))
	renameSQL := fmt.Sprintf("ALTER INDEX %s RENAME TO %s;", ir.QuoteIdentifier(tempIndexName), ir.QuoteIdentifier(index.Name))

	return []RewriteStep{
		{
			SQL:                 concurrentSQL,
			CanRunInTransaction: false,
		},
		{
			SQL:                 waitSQL,
			CanRunInTransaction: true,
			Directive: &Directive{
				Type:    DirectiveTypeWait,
				Message: fmt.Sprintf("Creating index %s", tempIndexName),
			},
		},
		{
			SQL:                 dropSQL,
			CanRunInTransaction: true,
		},
		{
			SQL:                 renameSQL,
			CanRunInTransaction: true,
		},
	}
}

// generateIndexChangeRewrite generates rewrite steps for index modifications
func generateIndexChangeRewrite(indexDiff *diff.IndexDiff) []RewriteStep {
	// For index changes, we need to create new index, wait, drop old, rename
	tempIndexName := indexDiff.New.Name + "_pgschema_new"

	// Create temporary index with new definition
	tempIndex := *indexDiff.New
	tempIndex.Name = tempIndexName
	concurrentSQL := generateIndexSQL(&tempIndex, true)
	waitSQL := generateIndexWaitQueryWithName(tempIndexName)

	// Drop old index and rename new one
	dropSQL := fmt.Sprintf("DROP INDEX %s;", ir.QuoteIdentifier(indexDiff.Old.Name))
	renameSQL := fmt.Sprintf("ALTER INDEX %s RENAME TO %s;", ir.QuoteIdentifier(tempIndexName), ir.QuoteIdentifier(indexDiff.New.Name))

	return []RewriteStep{
		{
			SQL:                 concurrentSQL,
			CanRunInTransaction: false,
		},
		{
			SQL:                 waitSQL,
			CanRunInTransaction: true,
			Directive: &Directive{
				Type:    DirectiveTypeWait,
				Message: fmt.Sprintf("Creating index %s", tempIndexName),
			},
		},
		{
			SQL:                 dropSQL,
			CanRunInTransaction: true,
		},
		{
			SQL:                 renameSQL,
			CanRunInTransaction: true,
		},
	}
}

// generateConstraintRewrite generates rewrite steps for CHECK constraint operations
func generateConstraintRewrite(constraint *ir.Constraint) []RewriteStep {
	tableName := getTableNameWithSchema(constraint.Schema, constraint.Table)

	notValidSQL := fmt.Sprintf("ALTER TABLE %s\nADD CONSTRAINT %s %s NOT VALID;",
		tableName, ir.QuoteIdentifier(constraint.Name), constraint.CheckClause)
	validateSQL := fmt.Sprintf("ALTER TABLE %s VALIDATE CONSTRAINT %s;",
		tableName, ir.QuoteIdentifier(constraint.Name))

	return []RewriteStep{
		{
			SQL:                 notValidSQL,
			CanRunInTransaction: true,
		},
		{
			SQL:                 validateSQL,
			CanRunInTransaction: true,
		},
	}
}

// generateForeignKeyRewrite generates rewrite steps for FOREIGN KEY constraint operations
func generateForeignKeyRewrite(constraint *ir.Constraint) []RewriteStep {
	tableName := getTableNameWithSchema(constraint.Schema, constraint.Table)

	// Build foreign key clause
	var columnNames []string
	for _, col := range constraint.Columns {
		columnNames = append(columnNames, col.Name)
	}

	var refColumnNames []string
	for _, col := range constraint.ReferencedColumns {
		refColumnNames = append(refColumnNames, col.Name)
	}

	refTableName := getTableNameWithSchema(constraint.ReferencedSchema, constraint.ReferencedTable)

	fkClause := fmt.Sprintf("FOREIGN KEY (%s) REFERENCES %s (%s)",
		joinStrings(columnNames, ", "),
		refTableName,
		joinStrings(refColumnNames, ", "))

	// Add ON UPDATE/DELETE clauses if specified (in correct order)
	if constraint.UpdateRule != "" && constraint.UpdateRule != "NO ACTION" {
		fkClause += fmt.Sprintf(" ON UPDATE %s", constraint.UpdateRule)
	}
	if constraint.DeleteRule != "" && constraint.DeleteRule != "NO ACTION" {
		fkClause += fmt.Sprintf(" ON DELETE %s", constraint.DeleteRule)
	}

	// Add DEFERRABLE clauses if specified
	if constraint.Deferrable {
		fkClause += " DEFERRABLE"
		if constraint.InitiallyDeferred {
			fkClause += " INITIALLY DEFERRED"
		}
	}

	notValidSQL := fmt.Sprintf("ALTER TABLE %s\nADD CONSTRAINT %s %s NOT VALID;",
		tableName, ir.QuoteIdentifier(constraint.Name), fkClause)
	validateSQL := fmt.Sprintf("ALTER TABLE %s VALIDATE CONSTRAINT %s;",
		tableName, ir.QuoteIdentifier(constraint.Name))

	return []RewriteStep{
		{
			SQL:                 notValidSQL,
			CanRunInTransaction: true,
		},
		{
			SQL:                 validateSQL,
			CanRunInTransaction: true,
		},
	}
}

// generateColumnNotNullRewrite generates rewrite steps for SET NOT NULL operations
func generateColumnNotNullRewrite(_ *diff.ColumnDiff, path string) []RewriteStep {
	// Parse path (schema.table.column) to extract schema, table, and column names
	parts := strings.Split(path, ".")
	if len(parts) != 3 {
		// Fallback: should not happen, but return empty if path format is unexpected
		return nil
	}

	schema := parts[0]
	table := parts[1]
	column := parts[2]

	tableName := getTableNameWithSchema(schema, table)
	constraintName := fmt.Sprintf("%s_not_null", column)

	// Step 1: Add CHECK constraint with NOT VALID
	addConstraintSQL := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s IS NOT NULL) NOT VALID;",
		tableName, ir.QuoteIdentifier(constraintName), column)

	// Step 2: Validate the constraint
	validateConstraintSQL := fmt.Sprintf("ALTER TABLE %s VALIDATE CONSTRAINT %s;",
		tableName, ir.QuoteIdentifier(constraintName))

	// Step 3: Set column to NOT NULL
	setNotNullSQL := fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET NOT NULL;",
		tableName, column)

	// Step 4: Drop CHECK constraint
	dropConstraintSQL := fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;",
		tableName, ir.QuoteIdentifier(constraintName))

	return []RewriteStep{
		{
			SQL:                 addConstraintSQL,
			CanRunInTransaction: true,
		},
		{
			SQL:                 validateConstraintSQL,
			CanRunInTransaction: true,
		},
		{
			SQL:                 setNotNullSQL,
			CanRunInTransaction: true,
		},
		{
			SQL:                 dropConstraintSQL,
			CanRunInTransaction: true,
		},
	}
}

// generateIndexSQL generates CREATE INDEX statement
func generateIndexSQL(index *ir.Index, isConcurrent bool) string {
	var sql strings.Builder

	sql.WriteString("CREATE")
	if index.Type == ir.IndexTypeUnique {
		sql.WriteString(" UNIQUE")
	}
	sql.WriteString(" INDEX")
	if isConcurrent {
		sql.WriteString(" CONCURRENTLY")
	}
	sql.WriteString(" IF NOT EXISTS ")
	sql.WriteString(ir.QuoteIdentifier(index.Name))
	sql.WriteString(" ON ")

	tableName := getTableNameWithSchema(index.Schema, index.Table)
	sql.WriteString(tableName)

	if index.Method != "" && index.Method != "btree" {
		sql.WriteString(" USING ")
		sql.WriteString(index.Method)
	}

	sql.WriteString(" (")

	var columnParts []string
	for _, col := range index.Columns {
		part := col.Name
		if col.Direction != "" && col.Direction != "ASC" {
			part += " " + col.Direction
		}
		if col.Operator != "" {
			part += " " + col.Operator
		}
		columnParts = append(columnParts, part)
	}

	sql.WriteString(joinStrings(columnParts, ", "))
	sql.WriteString(")")

	if index.Where != "" {
		sql.WriteString(" WHERE ")
		sql.WriteString(index.Where)
	}

	sql.WriteString(";")
	return sql.String()
}

// generateIndexWaitQueryWithName creates a wait query for monitoring concurrent index creation
func generateIndexWaitQueryWithName(indexName string) string {
	return fmt.Sprintf(`SELECT 
    COALESCE(i.indisvalid, false) as done,
    CASE 
        WHEN p.blocks_total > 0 THEN p.blocks_done * 100 / p.blocks_total
        ELSE 0
    END as progress
FROM pg_class c
LEFT JOIN pg_index i ON c.oid = i.indexrelid
LEFT JOIN pg_stat_progress_create_index p ON c.oid = p.index_relid
WHERE c.relname = '%s';`, indexName)
}

// Helper functions

func getTableNameWithSchema(schema, table string) string {
	if schema != "" && schema != "public" {
		return fmt.Sprintf("%s.%s", schema, table)
	}
	return table
}

func joinStrings(strs []string, sep string) string {
	if len(strs) == 0 {
		return ""
	}
	if len(strs) == 1 {
		return strs[0]
	}

	var result strings.Builder
	result.WriteString(strs[0])
	for _, s := range strs[1:] {
		result.WriteString(sep)
		result.WriteString(s)
	}
	return result.String()
}

// detectColumnRenamePattern detects if a sequence of steps represents a column rename:
// Pattern: DROP COLUMN + ADD COLUMN + COMMENT ON COLUMN with 'RENAME OF' syntax
// Returns:
// - true if pattern is detected
// - schema, table, oldName, newName if pattern is detected
// - the indices of the three steps in the slice
func detectColumnRenamePattern(steps []Step, startIdx int) (bool, string, string, string, string, int, int, int) {
	if startIdx+2 >= len(steps) {
		return false, "", "", "", "", -1, -1, -1
	}

	// Step 1: DROP COLUMN
	dropStep := steps[startIdx]
	if dropStep.Type != "table.column" || dropStep.Operation != "drop" {
		return false, "", "", "", "", -1, -1, -1
	}

	// Parse DROP path (schema.table.column)
	dropParts := strings.Split(dropStep.Path, ".")
	if len(dropParts) != 3 {
		return false, "", "", "", "", -1, -1, -1
	}
	dropSchema := dropParts[0]
	dropTable := dropParts[1]
	oldColumnName := dropParts[2]

	// Step 2: ADD COLUMN (should be same table)
	addStep := steps[startIdx+1]
	if addStep.Type != "table.column" || addStep.Operation != "create" {
		return false, "", "", "", "", -1, -1, -1
	}

	// Parse ADD path
	addParts := strings.Split(addStep.Path, ".")
	if len(addParts) != 3 || addParts[0] != dropSchema || addParts[1] != dropTable {
		return false, "", "", "", "", -1, -1, -1
	}
	newColumnName := addParts[2]

	// Step 3: COMMENT ON COLUMN with 'RENAME OF' pattern
	commentStep := steps[startIdx+2]
	if commentStep.Type != "table.column.comment" || commentStep.Operation != "create" {
		return false, "", "", "", "", -1, -1, -1
	}

	// Parse COMMENT path - should reference the NEW column
	commentParts := strings.Split(commentStep.Path, ".")
	if len(commentParts) != 3 || commentParts[0] != dropSchema || commentParts[1] != dropTable || commentParts[2] != newColumnName {
		return false, "", "", "", "", -1, -1, -1
	}

	// Check if comment contains 'RENAME OF' pattern
	// Format: COMMENT ON COLUMN schema.table.column IS 'RENAME OF old_name';
	// or: COMMENT ON COLUMN schema.table.column IS 'RENAME OF schema.table.old_name';
	if !strings.Contains(commentStep.SQL, "RENAME OF") {
		return false, "", "", "", "", -1, -1, -1
	}

	// Extract old column name from comment if it matches the dropped column
	// Check multiple formats:
	// - 'RENAME OF first_name'
	// - 'RENAME OF "first_name"'
	// - 'RENAME OF employee.first_name'
	// - 'RENAME OF public.employee.first_name'
	foundMatch := false

	// Check exact column name
	if strings.Contains(commentStep.SQL, fmt.Sprintf("RENAME OF %s", oldColumnName)) {
		foundMatch = true
	}

	// Check quoted column name
	if !foundMatch && strings.Contains(commentStep.SQL, fmt.Sprintf("RENAME OF \"%s\"", oldColumnName)) {
		foundMatch = true
	}

	// Check with table.column format
	if !foundMatch && strings.Contains(commentStep.SQL, fmt.Sprintf("RENAME OF %s.%s", dropTable, oldColumnName)) {
		foundMatch = true
	}

	// Check with schema.table.column format
	if !foundMatch && strings.Contains(commentStep.SQL, fmt.Sprintf("RENAME OF %s.%s.%s", dropSchema, dropTable, oldColumnName)) {
		foundMatch = true
	}

	if !foundMatch {
		return false, "", "", "", "", -1, -1, -1
	}

	return true, dropSchema, dropTable, oldColumnName, newColumnName, startIdx, startIdx + 1, startIdx + 2
}

// rewriteColumnRenamesInGroup detects column rename patterns (DROP + ADD + COMMENT)
// and rewrites them as ALTER TABLE ... RENAME COLUMN operations
func rewriteColumnRenamesInGroup(group *ExecutionGroup) {
	var newSteps []Step
	i := 0

	for i < len(group.Steps) {
		// Check if we have a rename pattern starting at position i
		isRename, schema, table, oldName, newName, _, _, _ := detectColumnRenamePattern(group.Steps, i)

		if isRename {
			// Build the RENAME COLUMN SQL
			qualifiedTable := fmt.Sprintf("%s.%s", schema, table)
			if schema == "public" {
				qualifiedTable = table
			}
			renameSql := fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s;",
				ir.QuoteIdentifier(qualifiedTable), ir.QuoteIdentifier(oldName), ir.QuoteIdentifier(newName))

			// Create a single rename step
			renameStep := Step{
				SQL:       renameSql,
				Type:      "table.column",
				Operation: "alter",
				Path:      fmt.Sprintf("%s.%s.%s", schema, table, oldName), // Reference the old name for clarity
			}

			newSteps = append(newSteps, renameStep)

			// Keep the comment step (it's the marker for the rename operation)
			// This is useful for documentation and potential rollback logic
			newSteps = append(newSteps, group.Steps[i+2])

			// Skip the three original steps
			i += 3
		} else {
			// Keep the step as-is
			newSteps = append(newSteps, group.Steps[i])
			i++
		}
	}

	// Update the group with rewritten steps
	group.Steps = newSteps
}

// processRenamesInGroups applies rename detection and rewriting to all groups
func processRenamesInGroups(groups []ExecutionGroup) []ExecutionGroup {
	for i := range groups {
		rewriteColumnRenamesInGroup(&groups[i])
	}
	return groups
}
