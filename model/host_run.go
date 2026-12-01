package store

// HostRun is a host's recap line for one run, joined with the run in the
// query APIs. The seven recap counters are held via TaskCounters.
type HostRun struct {
	RunID  uint64     `gorm:"primaryKey"`
	HostID uint64     `gorm:"primaryKey"`
	Run    *RunRecord `gorm:"foreignKey:RunID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	Host   *Host      `gorm:"foreignKey:HostID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	Status string
	TaskCounters
}
