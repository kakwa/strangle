package store

// Group is a named set of users, global to the server.
type Group struct {
	ID    uint64        `gorm:"primaryKey"`
	Name  string        `gorm:"size:255;not null;uniqueIndex"`
	Users []*UserRecord `gorm:"many2many:group_users;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
}

func (Group) TableName() string { return "groups" }
