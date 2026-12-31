package execution

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	chattitleuc "github.com/n-r-w/subfleet/internal/usecase/chattitle"
)

// LoadFirstPrompt loads the committed prompt at position 0 for attemptID along with project metadata.
func (s *Service) LoadFirstPrompt(
	ctx context.Context, taskID string, attemptID int64,
) (chattitleuc.PromptRecord, bool, error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return chattitleuc.PromptRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	const promptQuery = `
		SELECT
			mc.title_source,
			msg.body,
			msg.images,
			coalesce(o.physical_cwd, ''),
			coalesce(o.git_common_dir, ''),
			coalesce(w.project_key, '')
		FROM managed_chats mc
		JOIN orchestrators o ON o.id = mc.orchestrator_id
		JOIN managed_members mm ON mm.owner = mc.orchestrator_id AND mm.attempt_id = ? AND mm.position = 0
		JOIN managed_messages msg ON msg.owner = mm.owner AND msg.id = mm.message_id
		LEFT JOIN worktrees w ON w.id = o.worktree_id
		WHERE mc.orchestrator_id = ?`

	var (
		titleSource        string
		body               string
		imagesJSON         string
		physicalCWD        string
		gitCommonDir       string
		worktreeProjectKey string
	)
	err = tx.QueryRowContext(ctx, promptQuery, attemptID, taskID).Scan(
		&titleSource, &body, &imagesJSON, &physicalCWD, &gitCommonDir, &worktreeProjectKey,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return chattitleuc.PromptRecord{}, false, nil
	}
	if err != nil {
		return chattitleuc.PromptRecord{}, false, err
	}

	imageCount, err := countImageManifest(imagesJSON)
	if err != nil {
		return chattitleuc.PromptRecord{}, false, err
	}
	projectKey, projectName, err := resolveChatProject(ctx, tx, gitCommonDir, physicalCWD, worktreeProjectKey)
	if err != nil {
		return chattitleuc.PromptRecord{}, false, err
	}

	return chattitleuc.PromptRecord{
		TaskID:      taskID,
		TitleSource: titleSource,
		Body:        body,
		ImageCount:  imageCount,
		ProjectKey:  projectKey,
		ProjectName: projectName,
	}, true, nil
}

// ApplyGeneratedTitle atomically replaces a fallback title with a generated title without advancing revision.
func (s *Service) ApplyGeneratedTitle(ctx context.Context, taskID, title string) (bool, error) {
	var applied bool
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		const updateTitle = `UPDATE managed_chats SET title=?, title_source=? WHERE orchestrator_id=? AND title_source=?`
		res, execErr := tx.ExecContext(
			ctx, updateTitle, title, chat.TitleSourceGenerated, taskID, chat.TitleSourceFallback,
		)
		if execErr != nil {
			return execErr
		}
		affected, rowsErr := res.RowsAffected()
		if rowsErr != nil {
			return rowsErr
		}
		applied = affected > 0
		return nil
	})
	return applied, err
}

// countImageManifest counts attached images from the JSON manifest without reading image blobs.
func countImageManifest(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	var images []chat.Image
	if err := json.Unmarshal([]byte(raw), &images); err != nil {
		return 0, err
	}
	return len(images), nil
}

// resolveChatProject resolves the registered project key and visible project label for a chat origin.
func resolveChatProject(
	ctx context.Context,
	tx *sql.Tx,
	gitCommonDir, physicalCWD, worktreeProjectKey string,
) (mo.Option[string], string, error) {
	candidateKey := worktreeProjectKey
	if candidateKey == "" && (gitCommonDir != "" || physicalCWD != "") {
		candidateKey = projectid.Key(gitCommonDir, physicalCWD)
	}
	if candidateKey != "" {
		const projectQuery = `SELECT name, display_name FROM projects WHERE key = ?`
		var name string
		var displayName mo.Option[string]
		err := tx.QueryRowContext(ctx, projectQuery, candidateKey).Scan(&name, &displayName)
		if err == nil {
			return mo.Some(candidateKey), cmp.Or(displayName.OrEmpty(), name), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return mo.None[string](), "", err
		}
	}
	identity := projectid.Identity(gitCommonDir, physicalCWD)
	if identity.Path == "" {
		return mo.None[string](), "", nil
	}
	return mo.None[string](), identity.Name, nil
}
