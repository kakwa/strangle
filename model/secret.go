package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// SecretRecord is one named secret document stored in the database, scoped to
// a project. Playbooks declare the names they need in strangle.yml; the worker
// resolves the values at run time and injects them under the strangle_secrets
// variable, so secret material never has to live on the project checkout's
// disk.
type SecretRecord struct {
	ID        uint64  `gorm:"primaryKey"`
	ProjectID uint64  `gorm:"not null;index;uniqueIndex:idx_secrets_project_name,priority:1"`
	Project   Project `gorm:"foreignKey:ProjectID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	Name      string  `gorm:"size:255;not null;uniqueIndex:idx_secrets_project_name,priority:2"`
	// Value holds the secret document as authored. It is JSON-like; the
	// worker parses valid JSON into a structured variable and otherwise
	// exposes it as a string.
	Value string `gorm:"type:text;not null"`
	// CreatedAt and UpdatedAt track when the secret was first stored and
	// last rotated.
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName pins the table name; gorm's default for SecretRecord would be
// secret_records.
func (SecretRecord) TableName() string { return "secrets" }

// ErrSecretExists reports a secret-name conflict within one project.
var ErrSecretExists = errors.New("secret already exists")

// ListSecrets returns the secrets stored for one project, in name order.
func (d *DB) ListSecrets(ctx context.Context, projectID uint64) ([]SecretRecord, error) {
	var secrets []SecretRecord
	err := d.gdb.WithContext(ctx).
		Where("project_id = ?", projectID).
		Order("name").
		Find(&secrets).Error
	return secrets, err
}

// Secret returns one secret by name from a project. It returns ErrNotFound
// when the project has no secret of that name.
func (d *DB) Secret(ctx context.Context, projectID uint64, name string) (SecretRecord, error) {
	var secret SecretRecord
	err := d.gdb.WithContext(ctx).
		Where("project_id = ? AND name = ?", projectID, name).
		First(&secret).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return SecretRecord{}, fmt.Errorf("secret %q: %w", name, ErrNotFound)
		}
		return SecretRecord{}, err
	}
	return secret, nil
}

// AddSecret stores a new secret for a project. It fails with ErrSecretExists
// when the project already has a secret of that name.
func (d *DB) AddSecret(ctx context.Context, secret SecretRecord) error {
	if secret.ProjectID == 0 {
		return errors.New("secret requires a project")
	}
	if secret.Value == "" {
		return errors.New("secret requires a value")
	}
	if err := d.gdb.WithContext(ctx).Create(&secret).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return fmt.Errorf("secret %q: %w", secret.Name, ErrSecretExists)
		}
		return fmt.Errorf("insert secret %q: %w", secret.Name, err)
	}
	return nil
}

// UpdateSecret replaces the value of an existing secret. It returns
// ErrNotFound when the project has no secret of that name.
func (d *DB) UpdateSecret(ctx context.Context, projectID uint64, name, value string) (SecretRecord, error) {
	if value == "" {
		return SecretRecord{}, errors.New("secret requires a value")
	}
	var secret SecretRecord
	if err := d.gdb.WithContext(ctx).
		Where("project_id = ? AND name = ?", projectID, name).
		First(&secret).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return SecretRecord{}, fmt.Errorf("secret %q: %w", name, ErrNotFound)
		}
		return SecretRecord{}, err
	}
	secret.Value = value
	if err := d.gdb.WithContext(ctx).Save(&secret).Error; err != nil {
		return SecretRecord{}, fmt.Errorf("update secret %q: %w", name, err)
	}
	return secret, nil
}

// DeleteSecret removes one secret by name from a project. It returns
// ErrNotFound when the project has no secret of that name.
func (d *DB) DeleteSecret(ctx context.Context, projectID uint64, name string) error {
	res := d.gdb.WithContext(ctx).
		Where("project_id = ? AND name = ?", projectID, name).
		Delete(&SecretRecord{})
	if res.Error != nil {
		return fmt.Errorf("delete secret %q: %w", name, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("secret %q: %w", name, ErrNotFound)
	}
	return nil
}
