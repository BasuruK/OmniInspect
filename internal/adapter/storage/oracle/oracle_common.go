package oracle

// Methods shared by both Oracle adapters (ODPI-C on Windows, go-ora elsewhere).
// They only call FetchWithParams / ExecuteStatement, so they are driver neutral.
// Moved verbatim from oracle_adapter.go; behaviour is unchanged.

import (
	"context"
	"fmt"
)

// PackageExists checks that both the specification and body exist and are valid.
func (oa *OracleAdapter) PackageExists(ctx context.Context, packageName string) (bool, error) {
	query := `SELECT COUNT(1)
			FROM user_objects spec
			JOIN user_objects body ON body.object_name = spec.object_name
				AND body.object_type = 'PACKAGE BODY'
				AND body.status = 'VALID'
			WHERE spec.object_type = 'PACKAGE'
			AND spec.object_name = UPPER(:packageName)
			AND spec.status = 'VALID'`

	results, err := oa.FetchWithParams(ctx, query, map[string]interface{}{
		"packageName": packageName,
	})

	if err != nil {
		return false, err
	}
	if len(results) == 0 {
		return false, fmt.Errorf("no results returned from package existence query")
	}

	count, err := parseCountResult(results)
	if err != nil {
		return false, fmt.Errorf("failed to parse count result: %w", err)
	}

	return count > 0, nil
}

// ProcedureExists checks if a procedure exists inside the given package in the connected Oracle database.
func (oa *OracleAdapter) ProcedureExists(ctx context.Context, packageName string, procedureName string) (bool, error) {
	query := `SELECT COUNT(1)
				FROM user_procedures p
				JOIN user_objects spec
				ON spec.object_name = p.object_name
				AND spec.object_type = 'PACKAGE'
				AND spec.status = 'VALID'
				JOIN user_objects body
				ON body.object_name = p.object_name
				AND body.object_type = 'PACKAGE BODY'
				AND body.status = 'VALID'
				WHERE p.object_name = UPPER(:packageName)
				AND p.procedure_name = UPPER(:procedureName)
				AND p.object_type = 'PACKAGE'`

	results, err := oa.FetchWithParams(ctx, query, map[string]interface{}{
		"packageName":   packageName,
		"procedureName": procedureName,
	})

	if err != nil {
		return false, err
	}
	if len(results) == 0 {
		return false, fmt.Errorf("no results returned from procedure existence query")
	}

	count, err := parseCountResult(results)
	if err != nil {
		return false, fmt.Errorf("failed to parse count result: %w", err)
	}

	return count > 0, nil
}

// DeployPackages deploys the given SQL package to the connected Oracle database.
// Package structure should contain Package Specification and Package Body as a single string in the correct order.
func (oa *OracleAdapter) DeployPackages(ctx context.Context, sequences []string, types []string, packageSpec []string, packageBody []string) error {
	// Execution Order: Sequence -> Package Specification -> Package Body
	// The loops are nil safe, so empty slices will be skipped.
	// Step 1: Deploy Sequences
	for _, seq := range sequences {
		if err := oa.ExecuteStatement(ctx, seq); err != nil {
			return fmt.Errorf("failed to deploy sequence: %s", err)
		}
	}

	// Step 2: Deploy Types
	for _, t := range types {
		if err := oa.ExecuteStatement(ctx, t); err != nil {
			return fmt.Errorf("failed to deploy type: %s", err)
		}
	}
	// Step 3: Deploy Package Specifications
	for _, spec := range packageSpec {
		if err := oa.ExecuteStatement(ctx, spec); err != nil {
			return fmt.Errorf("failed to deploy package specification: %s", err)
		}
	}

	// Step 4: Deploy Package Body
	for _, body := range packageBody {
		if err := oa.ExecuteStatement(ctx, body); err != nil {
			return fmt.Errorf("failed to deploy package body: %s", err)
		}
	}

	return nil
}

// DeployFile deploys a SQL file content to the connected Oracle database.
func (oa *OracleAdapter) DeployFile(ctx context.Context, sqlContent string) error {
	sequences, types, packageSpecs, packageBodies, err := Extract(sqlContent)
	if err != nil {
		return fmt.Errorf("failed to extract SQL content: %s", err)
	}

	if err := oa.DeployPackages(ctx, sequences, types, packageSpecs, packageBodies); err != nil {
		return fmt.Errorf("failed to deploy SQL content: %s", err)
	}

	return nil
}
