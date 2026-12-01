package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kakwa/strangle/config"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SSHKeyRecord is one private key stored in the database, scoped to a
// collection. Workers offer these keys when they dial hosts over the
// Go-managed SSH transport, so key material never has to live on disk.
type SSHKeyRecord struct {
	ID           uint64     `gorm:"primaryKey"`
	CollectionID uint64     `gorm:"not null;index;uniqueIndex:idx_ssh_keys_collection_name,priority:1"`
	Collection   Collection `gorm:"foreignKey:CollectionID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	Name         string     `gorm:"size:255;not null;uniqueIndex:idx_ssh_keys_collection_name,priority:2"`
	// PrivateKey holds the full PEM-encoded private key.
	PrivateKey string `gorm:"type:text;not null"`
	// Passphrase decrypts PrivateKey when it is passphrase-protected.
	Passphrase string `gorm:"size:512"`
	CreatedAt  time.Time
}

// TableName pins the table name; gorm's default for SSHKeyRecord would be
// ssh_key_records.
func (SSHKeyRecord) TableName() string { return "ssh_keys" }

// ErrSSHKeyExists reports a key-name conflict within one collection.
var ErrSSHKeyExists = errors.New("ssh key already exists")

// CollectionID resolves an org/collection pair to the ID of its row. An
// empty org names the default organization; an unknown pair is ErrNotFound.
func (d *DB) CollectionID(ctx context.Context, org, name string) (uint64, error) {
	if org == "" {
		org = cfg.DefaultOrg
	}
	var orgID uint64
	if err := d.gdb.WithContext(ctx).Model(&Org{}).Where("name = ?", org).Pluck("id", &orgID).Error; err != nil {
		return 0, fmt.Errorf("resolve org %q: %w", org, err)
	}
	if orgID == 0 {
		return 0, fmt.Errorf("org %q: %w", org, ErrNotFound)
	}
	var coll Collection
	err := d.gdb.WithContext(ctx).Where("org_id = ? AND name = ?", orgID, name).First(&coll).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, fmt.Errorf("collection %q in org %q: %w", name, org, ErrNotFound)
		}
		return 0, err
	}
	return coll.ID, nil
}

// ListSSHKeys returns the keys stored for one collection, in name order.
func (d *DB) ListSSHKeys(ctx context.Context, collectionID uint64) ([]SSHKeyRecord, error) {
	var keys []SSHKeyRecord
	err := d.gdb.WithContext(ctx).
		Where("collection_id = ?", collectionID).
		Order("name").
		Find(&keys).Error
	return keys, err
}

// AddSSHKey stores a new key for a collection. It fails with
// ErrSSHKeyExists when the collection already has a key of that name.
func (d *DB) AddSSHKey(ctx context.Context, key SSHKeyRecord) error {
	if key.CollectionID == 0 {
		return errors.New("ssh key requires a collection")
	}
	if key.PrivateKey == "" {
		return errors.New("ssh key requires private key material")
	}
	if err := d.gdb.WithContext(ctx).Create(&key).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return fmt.Errorf("ssh key %q: %w", key.Name, ErrSSHKeyExists)
		}
		return fmt.Errorf("insert ssh key %q: %w", key.Name, err)
	}
	return nil
}

// syncSSHKeys upserts the private keys declared in collection.yml. Keys added
// through the API are left alone, so operators can still manage keys without
// editing the file. The file is authoritative for the keys it does declare:
// changing a key's material in YAML overwrites the stored value at startup.
func syncSSHKeys(tx *gorm.DB, collectionID uint64, keys []cfg.SSHKeySpec) error {
	for _, key := range keys {
		record := SSHKeyRecord{
			CollectionID: collectionID,
			Name:         key.Name,
			PrivateKey:   key.PrivateKey,
			Passphrase:   key.Passphrase,
		}
		err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "collection_id"}, {Name: "name"}},
			DoUpdates: clause.AssignmentColumns([]string{"private_key", "passphrase"}),
		}).Create(&record).Error
		if err != nil {
			return fmt.Errorf("sync ssh key %q: %w", key.Name, err)
		}
	}
	return nil
}

// DeleteSSHKey removes one key by name from a collection. It returns
// ErrNotFound when the collection has no key of that name.
func (d *DB) DeleteSSHKey(ctx context.Context, collectionID uint64, name string) error {
	res := d.gdb.WithContext(ctx).
		Where("collection_id = ? AND name = ?", collectionID, name).
		Delete(&SSHKeyRecord{})
	if res.Error != nil {
		return fmt.Errorf("delete ssh key %q: %w", name, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("ssh key %q: %w", name, ErrNotFound)
	}
	return nil
}
