package store

import (
	"context"
	"errors"

	"github.com/kakwa/strangle/common/auth"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ProjectMemberRecord is one user-to-project grant. The project
// name is the same globally unique identifier exposed by the versioned API.
type ProjectMemberRecord struct {
	ID       uint64 `gorm:"primaryKey"`
	Username string `gorm:"size:255;uniqueIndex:idx_project_member"`
	Project  string `gorm:"size:255;uniqueIndex:idx_project_member"`
}

func (ProjectMemberRecord) TableName() string { return "project_members" }

// ProjectAccess implements auth.ProjectAccess on the
// project_members table.
type ProjectAccess struct {
	db *gorm.DB
}

// Access returns the project membership store backed by this database.
func (d *DB) Access() *ProjectAccess {
	return &ProjectAccess{db: d.gdb}
}

func (a *ProjectAccess) Add(ctx context.Context, username, project string) error {
	if username == "" || project == "" {
		return auth.ErrInvalidMembership
	}
	rec := ProjectMemberRecord{Username: username, Project: project}
	return a.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rec).Error
}

func (a *ProjectAccess) Remove(ctx context.Context, username, project string) error {
	return a.db.WithContext(ctx).
		Where("username = ? AND project = ?", username, project).
		Delete(&ProjectMemberRecord{}).Error
}

func (a *ProjectAccess) List(ctx context.Context, username string) ([]auth.ProjectMembership, error) {
	q := a.db.WithContext(ctx).Model(&ProjectMemberRecord{}).Order("username, project")
	if username != "" {
		q = q.Where("username = ?", username)
	}
	var recs []ProjectMemberRecord
	if err := q.Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]auth.ProjectMembership, 0, len(recs))
	for _, r := range recs {
		out = append(out, auth.ProjectMembership{
			Username: r.Username, Project: r.Project,
		})
	}
	return out, nil
}

func (a *ProjectAccess) HasAny(ctx context.Context) (bool, error) {
	var n int64
	if err := a.db.WithContext(ctx).Model(&ProjectMemberRecord{}).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (a *ProjectAccess) Allows(ctx context.Context, username, project string) (bool, error) {
	var n int64
	err := a.db.WithContext(ctx).Model(&ProjectMemberRecord{}).
		Where("username = ? AND project = ?", username, project).
		Count(&n).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	return n > 0, nil
}

func (a *ProjectAccess) Close() error { return nil }
