//go:build cgo

package doctor

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steveyegge/beads/internal/configfile"
	"github.com/steveyegge/beads/internal/types"
)

// TestCheckDuplicateIssues_ClosedIssuesExcluded verifies that closed issues
// are not flagged as duplicates (bug fix: bd-sali).
func TestCheckDuplicateIssues_ClosedIssuesExcluded(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	issues := []*types.Issue{
		{Title: "mol-feature-dev", Description: "Molecule for feature", Status: types.StatusClosed, Priority: 2, IssueType: types.TypeTask},
		{Title: "mol-feature-dev", Description: "Molecule for feature", Status: types.StatusClosed, Priority: 2, IssueType: types.TypeTask},
		{Title: "mol-feature-dev", Description: "Molecule for feature", Status: types.StatusClosed, Priority: 2, IssueType: types.TypeTask},
	}

	for _, issue := range issues {
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q (closed issues should be excluded)", check.Status, StatusOK)
		t.Logf("Message: %s", check.Message)
	}
}

// TestCheckDuplicateIssues_OpenDuplicatesDetected verifies that open issues
// with identical content ARE flagged as duplicates.
func TestCheckDuplicateIssues_OpenDuplicatesDetected(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	issues := []*types.Issue{
		{Title: "Fix auth bug", Description: "Users cannot login", Design: "Use OAuth", AcceptanceCriteria: "User can login", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeBug},
		{Title: "Fix auth bug", Description: "Users cannot login", Design: "Use OAuth", AcceptanceCriteria: "User can login", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeBug},
	}

	for _, issue := range issues {
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q (open duplicates should be detected)", check.Status, StatusWarning)
	}
	if check.Message != "1 duplicate issue(s) in 1 group(s)" {
		t.Errorf("Message = %q, want '1 duplicate issue(s) in 1 group(s)'", check.Message)
	}
}

// TestCheckDuplicateIssues_DifferentDesignNotDuplicate verifies that issues
// with same title+description but different design are NOT duplicates.
func TestCheckDuplicateIssues_DifferentDesignNotDuplicate(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	issues := []*types.Issue{
		{Title: "Fix auth bug", Description: "Users cannot login", Design: "Use OAuth", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeBug},
		{Title: "Fix auth bug", Description: "Users cannot login", Design: "Use SAML", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeBug},
	}

	for _, issue := range issues {
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q (different design = not duplicates)", check.Status, StatusOK)
		t.Logf("Message: %s", check.Message)
	}
}

// TestCheckDuplicateIssues_MixedOpenClosed verifies correct behavior when
// there are both open and closed issues with same content.
func TestCheckDuplicateIssues_MixedOpenClosed(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	openIssues := []*types.Issue{
		{Title: "Task A", Description: "Do something", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask},
		{Title: "Task A", Description: "Do something", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask},
	}

	for _, issue := range openIssues {
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	closedIssue := &types.Issue{Title: "Task A", Description: "Do something", Status: types.StatusClosed, Priority: 2, IssueType: types.TypeTask}
	if err := store.CreateIssue(ctx, closedIssue, "test"); err != nil {
		t.Fatalf("Failed to create issue: %v", err)
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q", check.Status, StatusWarning)
	}
	if check.Message != "1 duplicate issue(s) in 1 group(s)" {
		t.Errorf("Message = %q, want '1 duplicate issue(s) in 1 group(s)'", check.Message)
	}
}

// TestCheckDuplicateIssues_DeletedExcluded verifies deleted issues
// are excluded from duplicate detection.
func TestCheckDuplicateIssues_DeletedExcluded(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	issues := []*types.Issue{
		{Title: "Deleted issue", Description: "Was deleted", Status: types.StatusClosed, Priority: 2, IssueType: types.TypeTask},
		{Title: "Deleted issue", Description: "Was deleted", Status: types.StatusClosed, Priority: 2, IssueType: types.TypeTask},
	}

	for _, issue := range issues {
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q (closed/deleted issues should be excluded)", check.Status, StatusOK)
	}
}

// TestCheckDuplicateIssues_NoDatabase verifies graceful handling when no database exists.
func TestCheckDuplicateIssues_NoDatabase(t *testing.T) {
	tmpDir := t.TempDir()
	beadsDir := filepath.Join(tmpDir, ".beads")
	if err := os.Mkdir(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write metadata.json pointing to a unique nonexistent database so that
	// openStoreDB doesn't fall back to the shared default "beads" database.
	h := sha256.Sum256([]byte(t.Name() + fmt.Sprintf("%d", time.Now().UnixNano())))
	noDbName := "doctest_nodb_" + hex.EncodeToString(h[:6])
	cfg := configfile.DefaultConfig()
	cfg.Backend = configfile.BackendDolt
	cfg.DoltDatabase = noDbName
	if err := cfg.Save(beadsDir); err != nil {
		t.Fatalf("Failed to save config: %v", err)
	}

	check := CheckDuplicateIssues(tmpDir, false, 1000)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q", check.Status, StatusOK)
	}
	// When no Dolt database exists, openStoreDB may create an empty one but
	// the duplicate query will fail since no schema exists.
	wantMessages := []string{"N/A (no database)", "N/A (unable to query issues)"}
	found := false
	for _, msg := range wantMessages {
		if check.Message == msg {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Message = %q, want one of %v", check.Message, wantMessages)
	}
}

// TestCheckDuplicateIssues_OrchestratorUnderThreshold verifies that with orchestrator mode enabled,
// duplicates under the threshold are OK.
func TestCheckDuplicateIssues_OrchestratorUnderThreshold(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	for i := 0; i < 51; i++ {
		issue := &types.Issue{
			Title:       "Check own context limit",
			Description: "Wisp for patrol cycle",
			Status:      types.StatusOpen,
			Priority:    2,
			IssueType:   types.TypeTask,
		}
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), true, 1000)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q (under orchestrator threshold)", check.Status, StatusOK)
		t.Logf("Message: %s", check.Message)
	}
	if check.Message != "50 duplicate(s) detected (within orchestrator threshold of 1000)" {
		t.Errorf("Message = %q, want message about being within threshold", check.Message)
	}
}

// TestCheckDuplicateIssues_OrchestratorOverThreshold verifies that with orchestrator mode enabled,
// duplicates over the threshold still warn.
func TestCheckDuplicateIssues_OrchestratorOverThreshold(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	if err := store.SetConfig(ctx, "issue_prefix", "test"); err != nil {
		t.Fatalf("Failed to set issue_prefix: %v", err)
	}

	// Insert 51 duplicate issues (over threshold of 25) via raw SQL for speed.
	db := store.DB()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to begin transaction: %v", err)
	}
	for i := 0; i < 51; i++ {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO issues (id, title, description, design, acceptance_criteria, notes, status, priority, issue_type, created_at, updated_at)
			 VALUES (?, 'Runaway wisps', 'Too many wisps', '', '', '', 'open', 2, 'task', NOW(), NOW())`,
			fmt.Sprintf("test-%06d", i))
		if err != nil {
			_ = tx.Rollback()
			t.Fatalf("Failed to insert issue %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Failed to commit transaction: %v", err)
	}

	check := checkDuplicateIssuesDB(db, true, 25)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q (over orchestrator threshold)", check.Status, StatusWarning)
	}
	if check.Message != "50 duplicate issue(s) in 1 group(s)" {
		t.Errorf("Message = %q, want '50 duplicate issue(s) in 1 group(s)'", check.Message)
	}
}

// TestCheckDuplicateIssues_OrchestratorCustomThreshold verifies custom threshold works.
func TestCheckDuplicateIssues_OrchestratorCustomThreshold(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	if err := store.SetConfig(ctx, "issue_prefix", "test"); err != nil {
		t.Fatalf("Failed to set issue_prefix: %v", err)
	}

	// Insert 21 duplicate issues (over custom threshold of 10) via raw SQL.
	db := store.DB()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to begin transaction: %v", err)
	}
	for i := 0; i < 21; i++ {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO issues (id, title, description, design, acceptance_criteria, notes, status, priority, issue_type, created_at, updated_at)
			 VALUES (?, 'Custom threshold test', 'Test custom threshold', '', '', '', 'open', 2, 'task', NOW(), NOW())`,
			fmt.Sprintf("test-%06d", i))
		if err != nil {
			_ = tx.Rollback()
			t.Fatalf("Failed to insert issue %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Failed to commit transaction: %v", err)
	}

	check := checkDuplicateIssuesDB(db, true, 10)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q (over custom threshold of 10)", check.Status, StatusWarning)
	}
	if check.Message != "20 duplicate issue(s) in 1 group(s)" {
		t.Errorf("Message = %q, want '20 duplicate issue(s) in 1 group(s)'", check.Message)
	}
}

// TestCheckDuplicateIssues_NonOrchestratorMode verifies that without orchestrator mode,
// any duplicates are warnings (backward compatibility).
func TestCheckDuplicateIssues_NonOrchestratorMode(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	for i := 0; i < 51; i++ {
		issue := &types.Issue{
			Title:       "Duplicate task",
			Description: "Some task",
			Status:      types.StatusOpen,
			Priority:    2,
			IssueType:   types.TypeTask,
		}
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q (non-orchestrator should warn on any duplicates)", check.Status, StatusWarning)
	}
	if check.Message != "50 duplicate issue(s) in 1 group(s)" {
		t.Errorf("Message = %q, want '50 duplicate issue(s) in 1 group(s)'", check.Message)
	}
}

// TestCheckDuplicateIssues_MultipleDuplicateGroups verifies correct counting
// when there are multiple distinct groups of duplicates.
func TestCheckDuplicateIssues_MultipleDuplicateGroups(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	// Group A: 3 identical issues (2 duplicates)
	for i := 0; i < 3; i++ {
		issue := &types.Issue{
			Title:       "Auth bug",
			Description: "Login fails",
			Status:      types.StatusOpen,
			Priority:    1,
			IssueType:   types.TypeBug,
		}
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	// Group B: 2 identical issues (1 duplicate), different content from A
	for i := 0; i < 2; i++ {
		issue := &types.Issue{
			Title:       "Add dark mode",
			Description: "Users want dark mode",
			Status:      types.StatusOpen,
			Priority:    2,
			IssueType:   types.TypeFeature,
		}
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q", check.Status, StatusWarning)
	}
	if check.Message != "3 duplicate issue(s) in 2 group(s)" {
		t.Errorf("Message = %q, want '3 duplicate issue(s) in 2 group(s)'", check.Message)
	}
}

// TestCheckDuplicateIssues_ZeroDuplicatesNullHandling verifies that when no
// duplicates exist, the SQL SUM() returning NULL is handled correctly.
func TestCheckDuplicateIssues_ZeroDuplicatesNullHandling(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	issues := []*types.Issue{
		{Title: "Issue A", Description: "Unique A", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeTask},
		{Title: "Issue B", Description: "Unique B", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeTask},
		{Title: "Issue C", Description: "Unique C", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeTask},
	}

	for _, issue := range issues {
		if err := store.CreateIssue(ctx, issue, "test"); err != nil {
			t.Fatalf("Failed to create issue: %v", err)
		}
	}

	check := checkDuplicateIssuesDB(store.DB(), false, 1000)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q (no duplicates should be OK)", check.Status, StatusOK)
		t.Logf("Message: %s", check.Message)
	}
	if check.Message != "No duplicate issues" {
		t.Errorf("Message = %q, want 'No duplicate issues'", check.Message)
	}
}

// TestCheckChildParentDependenciesDB_NoDeps verifies OK when no dependencies exist.
func TestCheckChildParentDependenciesDB_NoDeps(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	// Create a parent issue and child issue with no dependencies
	parent := &types.Issue{Title: "Parent", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeEpic}
	if err := store.CreateIssue(ctx, parent, "test"); err != nil {
		t.Fatalf("Failed to create parent: %v", err)
	}

	check := checkChildParentDependenciesDB(store.DB())

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q", check.Status, StatusOK)
	}
	if check.Message != "No child→parent dependencies" {
		t.Errorf("Message = %q, want %q", check.Message, "No child→parent dependencies")
	}
}

// TestCheckChildParentDependenciesDB_BlockingDetected verifies warning when
// a child issue has a blocking dependency on its parent (deadlock pattern).
func TestCheckChildParentDependenciesDB_BlockingDetected(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	// Create parent and child issues
	parent := &types.Issue{Title: "Parent epic", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeEpic}
	if err := store.CreateIssue(ctx, parent, "test"); err != nil {
		t.Fatalf("Failed to create parent: %v", err)
	}

	child := &types.Issue{Title: "Child task", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask}
	if err := store.CreateIssue(ctx, child, "test"); err != nil {
		t.Fatalf("Failed to create child: %v", err)
	}

	// Set up child→parent blocking dependency via raw SQL.
	// The child ID must start with parent ID + "." to trigger the check.
	db := store.DB()
	childID := parent.ID + ".1"

	// Insert child issue with hierarchical ID
	_, err := db.ExecContext(ctx,
		`INSERT INTO issues (id, title, description, design, acceptance_criteria, notes, status, priority, issue_type, created_at, updated_at)
		 VALUES (?, 'Hierarchical child', '', '', '', '', 'open', 2, 'task', NOW(), NOW())`,
		childID)
	if err != nil {
		t.Fatalf("Failed to insert child: %v", err)
	}

	// Add blocking dependency: child depends on parent
	_, err = db.ExecContext(ctx,
		`INSERT INTO dependencies (id, issue_id, depends_on_issue_id, type, created_at, created_by) VALUES (UUID(), ?, ?, 'blocks', NOW(), 'test')`,
		childID, parent.ID)
	if err != nil {
		t.Fatalf("Failed to insert dependency: %v", err)
	}

	check := checkChildParentDependenciesDB(db)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q", check.Status, StatusWarning)
	}
	if check.Message == "" {
		t.Error("Message should not be empty")
	}
}

// TestCheckChildParentDependenciesDB_NonBlockingIgnored verifies that
// parent-child type dependencies (structural hierarchy) are NOT flagged.
func TestCheckChildParentDependenciesDB_NonBlockingIgnored(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	parent := &types.Issue{Title: "Parent", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeEpic}
	if err := store.CreateIssue(ctx, parent, "test"); err != nil {
		t.Fatalf("Failed to create parent: %v", err)
	}

	db := store.DB()
	childID := parent.ID + ".1"

	_, err := db.ExecContext(ctx,
		`INSERT INTO issues (id, title, description, design, acceptance_criteria, notes, status, priority, issue_type, created_at, updated_at)
		 VALUES (?, 'Hierarchical child', '', '', '', '', 'open', 2, 'task', NOW(), NOW())`,
		childID)
	if err != nil {
		t.Fatalf("Failed to insert child: %v", err)
	}

	// Add parent-child type dependency (NOT blocking — should be ignored)
	_, err = db.ExecContext(ctx,
		`INSERT INTO dependencies (id, issue_id, depends_on_issue_id, type, created_at, created_by) VALUES (UUID(), ?, ?, 'parent-child', NOW(), 'test')`,
		childID, parent.ID)
	if err != nil {
		t.Fatalf("Failed to insert dependency: %v", err)
	}

	check := checkChildParentDependenciesDB(db)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q (parent-child type should be ignored)", check.Status, StatusOK)
	}
}

func TestCheckOrphanedDependenciesDB_IssueToWispTargetIsNotOrphan(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	issue := &types.Issue{ID: "test-mixed-source", Title: "Source", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask}
	if err := store.CreateIssue(ctx, issue, "test"); err != nil {
		t.Fatalf("CreateIssue source: %v", err)
	}

	wisp := &types.Issue{ID: "test-wisp-target", Title: "Target wisp", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask, NoHistory: true}
	if err := store.CreateIssue(ctx, wisp, "test"); err != nil {
		t.Fatalf("CreateIssue wisp: %v", err)
	}

	dep := &types.Dependency{
		IssueID:     issue.ID,
		DependsOnID: wisp.ID,
		Type:        types.DepBlocks,
		CreatedAt:   time.Now(),
		CreatedBy:   "test",
	}
	if err := store.AddDependency(ctx, dep, "test"); err != nil {
		t.Fatalf("AddDependency issue->wisp: %v", err)
	}

	check := checkOrphanedDependenciesDB(store.DB())
	if check.Status != StatusOK {
		t.Fatalf("Status = %q, want %q; detail=%s", check.Status, StatusOK, check.Detail)
	}
}

func TestCheckOrphanedDependenciesDB_WispDependencyMissingTargetDetected(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	wisp := &types.Issue{ID: "test-wisp-source", Title: "Source wisp", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask, NoHistory: true}
	if err := store.CreateIssue(ctx, wisp, "test"); err != nil {
		t.Fatalf("CreateIssue wisp: %v", err)
	}

	db := store.DB()
	if _, err := db.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 0"); err != nil {
		t.Fatal(err)
	}
	_, err := db.ExecContext(ctx,
		`INSERT INTO wisp_dependencies (id, issue_id, depends_on_issue_id, type, created_at, created_by)
		 VALUES (UUID(), ?, ?, 'blocks', NOW(), 'test')`,
		wisp.ID, "test-missing-target")
	if err != nil {
		t.Fatalf("insert wisp orphan dependency: %v", err)
	}
	if _, err := db.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 1"); err != nil {
		t.Fatal(err)
	}

	check := checkOrphanedDependenciesDB(db)
	if check.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q", check.Status, StatusWarning)
	}
	if !strings.Contains(check.Detail, wisp.ID+"→test-missing-target") {
		t.Fatalf("Detail = %q, want missing wisp dependency", check.Detail)
	}
}

func TestCheckChildParentDependenciesDB_WispChildBlockingParentDetected(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	parent := &types.Issue{ID: "test-parent", Title: "Parent", Status: types.StatusOpen, Priority: 1, IssueType: types.TypeEpic}
	if err := store.CreateIssue(ctx, parent, "test"); err != nil {
		t.Fatalf("CreateIssue parent: %v", err)
	}

	child := &types.Issue{ID: "test-parent.1", Title: "Child wisp", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask, NoHistory: true}
	if err := store.CreateIssue(ctx, child, "test"); err != nil {
		t.Fatalf("CreateIssue child wisp: %v", err)
	}

	dep := &types.Dependency{
		IssueID:     child.ID,
		DependsOnID: parent.ID,
		Type:        types.DepBlocks,
		CreatedAt:   time.Now(),
		CreatedBy:   "test",
	}
	if err := store.AddDependency(ctx, dep, "test"); err != nil {
		t.Fatalf("AddDependency wisp child->parent: %v", err)
	}

	check := checkChildParentDependenciesDB(store.DB())
	if check.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q", check.Status, StatusWarning)
	}
	if !strings.Contains(check.Detail, child.ID+"→"+parent.ID) {
		t.Fatalf("Detail = %q, want child-parent dependency", check.Detail)
	}
}

// TestCheckTestPollution_NoTestIssues_NoServer verifies StatusOK when no Dolt
// server is reachable. This isolates BEADS_DOLT_PORT set by TestMain (which
// starts a Docker-based Dolt container on Ubuntu but not macOS) so the test
// exercises the "no database" code path deterministically on all platforms.
func TestCheckTestPollution_NoTestIssues_NoServer(t *testing.T) {
	for _, key := range []string{"BEADS_DOLT_PORT", "BEADS_DOLT_SERVER_PORT"} {
		if orig, ok := os.LookupEnv(key); ok {
			t.Cleanup(func() { os.Setenv(key, orig) })
			os.Unsetenv(key)
		}
	}

	tmpDir := t.TempDir()
	beadsDir := filepath.Join(tmpDir, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	check := CheckTestPollution(tmpDir)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q", check.Status, StatusOK)
	}
	if check.Message != "N/A (no database)" {
		t.Errorf("Message = %q, want %q", check.Message, "N/A (no database)")
	}
}

// TestCheckTestPollution_NoTestIssues_EmptyDB verifies StatusWarning when a
// Dolt server is running but the target database has no issues table (the
// "query failed" code path). Only runs when TestMain started a Dolt container.
func TestCheckTestPollution_NoTestIssues_EmptyDB(t *testing.T) {
	if doctorTestServerPort() == 0 {
		t.Skip("Dolt test server not available")
	}

	tmpDir := t.TempDir()
	beadsDir := filepath.Join(tmpDir, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	check := CheckTestPollution(tmpDir)

	if check.Status != StatusWarning {
		t.Errorf("Status = %q, want %q", check.Status, StatusWarning)
	}
	if check.Message != "N/A (query failed)" {
		t.Errorf("Message = %q, want %q", check.Message, "N/A (query failed)")
	}
}

// TestCheckGitConflicts_DoltBackend_NoDB verifies CheckGitConflicts returns N/A
// when the Dolt database directory doesn't exist.
func TestCheckGitConflicts_DoltBackend_NoDB(t *testing.T) {
	tmpDir := t.TempDir()
	beadsDir := filepath.Join(tmpDir, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Default backend is Dolt when no config exists
	check := CheckGitConflicts(tmpDir)

	if check.Status != StatusOK {
		t.Errorf("Status = %q, want %q", check.Status, StatusOK)
	}
	// Without a Dolt database, should report N/A
	wantMessages := []string{"N/A (no Dolt database)", "N/A (unable to open database)"}
	found := false
	for _, msg := range wantMessages {
		if check.Message == msg {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Message = %q, want one of %v", check.Message, wantMessages)
	}
}

// TestCheckGitConflicts_DoltBackend_Clean verifies CheckGitConflicts reports
// OK when a Dolt database exists with no merge conflicts (GH-2249).
func TestCheckGitConflicts_DoltBackend_Clean(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	// Create an issue so the DB isn't empty
	issue := &types.Issue{
		Title:     "Test issue",
		Status:    types.StatusOpen,
		Priority:  1,
		IssueType: types.TypeTask,
	}
	if err := store.CreateIssue(ctx, issue, "test"); err != nil {
		t.Fatalf("Failed to create issue: %v", err)
	}

	// Query dolt_conflicts directly — should be empty
	db := store.DB()
	rows, err := db.Query("SELECT `table`, num_conflicts FROM dolt_conflicts")
	if err != nil {
		t.Fatalf("Failed to query dolt_conflicts: %v", err)
	}
	hasConflicts := rows.Next()
	rows.Close()

	if hasConflicts {
		t.Fatal("Expected no conflicts in clean database")
	}
}

// TestCheckOrphanedDependenciesDB_CrossPrefixTargetIsNotOrphanRepro: a
// cross-repository edge (target prefix differs from the source's and is not
// held here) cannot be verified locally, so it must not be flagged (bd-zcpo44).
func TestCheckOrphanedDependenciesDB_CrossPrefixTargetIsNotOrphanRepro(t *testing.T) {
	store := newTestDoltStore(t, "test")
	ctx := context.Background()

	issue := &types.Issue{ID: "test-src", Title: "Source", Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask}
	if err := store.CreateIssue(ctx, issue, "test"); err != nil {
		t.Fatalf("CreateIssue source: %v", err)
	}
	dep := &types.Dependency{
		IssueID:     issue.ID,
		DependsOnID: "other-xyz",
		Type:        types.DepBlocks,
		CreatedAt:   time.Now(),
		CreatedBy:   "test",
	}
	if err := store.AddDependency(ctx, dep, "test"); err != nil {
		t.Fatalf("AddDependency cross-prefix: %v", err)
	}

	check := checkOrphanedDependenciesDB(store.DB())
	if check.Status != StatusOK {
		t.Fatalf("Status = %q, want %q (cross-prefix target is not verifiable here); message=%q detail=%q",
			check.Status, StatusOK, check.Message, check.Detail)
	}
}

func createDepTestIssue(t *testing.T, store interface {
	CreateIssue(context.Context, *types.Issue, string) error
}, id string, ephemeral bool) {
	t.Helper()
	issue := &types.Issue{ID: id, Title: "Issue " + id, Status: types.StatusOpen, Priority: 2, IssueType: types.TypeTask, Ephemeral: ephemeral, CreatedAt: time.Now()}
	if err := store.CreateIssue(context.Background(), issue, "test"); err != nil {
		t.Fatalf("CreateIssue %s: %v", id, err)
	}
}

func addDepTestEdge(t *testing.T, store interface {
	AddDependency(context.Context, *types.Dependency, string) error
}, source, target string, depType types.DependencyType) {
	t.Helper()
	dep := &types.Dependency{IssueID: source, DependsOnID: target, Type: depType, CreatedAt: time.Now(), CreatedBy: "test"}
	if err := store.AddDependency(context.Background(), dep, "test"); err != nil {
		t.Fatalf("AddDependency %s→%s: %v", source, target, err)
	}
}

// insertExternalTargetDep writes a raw edge whose target sits in
// depends_on_external, the shape migrations 0041/0047/0035 leave for every
// missing target, same-prefix ones included.
func insertExternalTargetDep(t *testing.T, db *sql.DB, table, source, target, depType string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 0"); err != nil {
		t.Fatal(err)
	}
	//nolint:gosec // G202: table is a fixed test-chosen name.
	if _, err := db.ExecContext(ctx,
		"INSERT INTO "+table+" (id, issue_id, depends_on_external, type, created_at, created_by) VALUES (UUID(), ?, ?, ?, NOW(), 'test')",
		source, target, depType); err != nil {
		t.Fatalf("insert %s %s→%s: %v", table, source, target, err)
	}
	if _, err := db.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 1"); err != nil {
		t.Fatal(err)
	}
}

// TestCheckOrphanedDependenciesDB_CrossPrefixTargetIsNotOrphan: an edge bd dep
// add stored to another repository's prefix is counted as not verifiable
// here, not reported as an orphan (bd-zcpo44, AC-1).
func TestCheckOrphanedDependenciesDB_CrossPrefixTargetIsNotOrphan(t *testing.T) {
	store := newTestDoltStore(t, "bd")
	createDepTestIssue(t, store, "bd-1", false)
	addDepTestEdge(t, store, "bd-1", "gt-9", types.DepBlocks)

	check := checkOrphanedDependenciesDB(store.DB())
	if check.Status != StatusOK {
		t.Fatalf("Status = %q, want %q; message=%q detail=%q", check.Status, StatusOK, check.Message, check.Detail)
	}
	if want := "No orphaned dependencies (1 cross-repository edge(s) not verifiable here)"; check.Message != want {
		t.Fatalf("Message = %q, want %q", check.Message, want)
	}
	if check.Detail != "" || check.Fix != "" {
		t.Fatalf("Detail = %q, Fix = %q, want both empty", check.Detail, check.Fix)
	}
}

// TestCheckOrphanedDependenciesDB_WarningCarriesCrossRepoNote: both union
// legs' cross-repository edges are counted in the note, and only the
// same-prefix edge whose target is gone is an orphan, even though its target
// sits in depends_on_external (bd-zcpo44, AC-3).
func TestCheckOrphanedDependenciesDB_WarningCarriesCrossRepoNote(t *testing.T) {
	store := newTestDoltStore(t, "bd")
	db := store.DB()
	createDepTestIssue(t, store, "bd-1", false)
	addDepTestEdge(t, store, "bd-1", "gt-9", types.DepBlocks)
	createDepTestIssue(t, store, "bd-wisp-src", true)
	addDepTestEdge(t, store, "bd-wisp-src", "gt-8", types.DepBlocks)
	insertExternalTargetDep(t, db, "dependencies", "bd-1", "bd-gone", "blocks")

	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM wisp_dependencies WHERE issue_id = 'bd-wisp-src' AND depends_on_external = 'gt-8'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("fixture: wisp_dependencies bd-wisp-src→gt-8 rows = %d, want 1", n)
	}

	check := checkOrphanedDependenciesDB(db)
	if check.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q; message=%q detail=%q", check.Status, StatusWarning, check.Message, check.Detail)
	}
	if want := "1 orphaned dependency reference(s) (2 cross-repository edge(s) not verifiable here)"; check.Message != want {
		t.Fatalf("Message = %q, want %q", check.Message, want)
	}
	if check.Detail != "bd-1→bd-gone" {
		t.Fatalf("Detail = %q, want %q", check.Detail, "bd-1→bd-gone")
	}
}

// TestCheckOrphanedDependenciesDB_DeletedHeldPrefixTargetIsOrphan: a missing
// target under allowed_prefixes (multi-hyphen ones included) is this
// database's own and so an orphan (bd-zcpo44, AC-4).
func TestCheckOrphanedDependenciesDB_DeletedHeldPrefixTargetIsOrphan(t *testing.T) {
	store := newTestDoltStore(t, "bd")
	db := store.DB()
	createDepTestIssue(t, store, "bd-1", false)
	if err := store.SetConfig(context.Background(), "allowed_prefixes", "gt, hq-cv"); err != nil {
		t.Fatal(err)
	}
	insertExternalTargetDep(t, db, "dependencies", "bd-1", "gt-9", "blocks")
	insertExternalTargetDep(t, db, "dependencies", "bd-1", "hq-cv-9", "blocks")

	check := checkOrphanedDependenciesDB(db)
	if check.Status != StatusWarning {
		t.Fatalf("Status = %q, want %q; message=%q detail=%q", check.Status, StatusWarning, check.Message, check.Detail)
	}
	if want := "2 orphaned dependency reference(s)"; check.Message != want {
		t.Fatalf("Message = %q, want %q", check.Message, want)
	}
	for _, edge := range []string{"bd-1→gt-9", "bd-1→hq-cv-9"} {
		if !strings.Contains(check.Detail, edge) {
			t.Errorf("Detail = %q, want it to name %s", check.Detail, edge)
		}
	}
}

// TestCheckOrphanedDependenciesDB_OutputUnchangedWithoutUnverifiableTargets:
// with no bare cross-repository edge the check's output is exactly what it was
// before the note existed (bd-zcpo44, AC-5).
func TestCheckOrphanedDependenciesDB_OutputUnchangedWithoutUnverifiableTargets(t *testing.T) {
	t.Run("external_ref_and_same_prefix_orphan", func(t *testing.T) {
		store := newTestDoltStore(t, "bd")
		db := store.DB()
		createDepTestIssue(t, store, "bd-1", false)
		insertExternalTargetDep(t, db, "dependencies", "bd-1", "external:gt:cap", "blocks")
		insertExternalTargetDep(t, db, "dependencies", "bd-1", "bd-gone", "blocks")

		got := checkOrphanedDependenciesDB(db)
		want := DoctorCheck{
			Name:    "Orphaned Dependencies",
			Status:  StatusWarning,
			Message: "1 orphaned dependency reference(s)",
			Detail:  "bd-1→bd-gone",
			Fix:     "Run 'bd doctor --fix' to remove orphaned dependencies",
		}
		if got != want {
			t.Fatalf("check = %#v, want %#v", got, want)
		}
	})

	t.Run("external_ref_only", func(t *testing.T) {
		store := newTestDoltStore(t, "bd")
		db := store.DB()
		createDepTestIssue(t, store, "bd-1", false)
		insertExternalTargetDep(t, db, "dependencies", "bd-1", "external:gt:cap", "blocks")

		got := checkOrphanedDependenciesDB(db)
		want := DoctorCheck{Name: "Orphaned Dependencies", Status: StatusOK, Message: "No orphaned dependencies"}
		if got != want {
			t.Fatalf("check = %#v, want %#v", got, want)
		}
	})
}
