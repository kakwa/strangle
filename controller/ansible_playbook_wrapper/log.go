package ansible_playbook_wrapper

import (
	"github.com/kakwa/strangle/model"
	"go.uber.org/zap/zapcore"
)

// playbookLogArray renders Ansible's play-level messages as structured log
// fields instead of flattening them into a single string.
type playbookLogArray []store.PlaybookLog

func (logs playbookLogArray) MarshalLogArray(enc zapcore.ArrayEncoder) error {
	for _, entry := range logs {
		if err := enc.AppendObject(playbookLogObject(entry)); err != nil {
			return err
		}
	}
	return nil
}

type playbookLogObject store.PlaybookLog

func (entry playbookLogObject) MarshalLogObject(enc zapcore.ObjectEncoder) error {
	enc.AddString("event", entry.Event)
	enc.AddString("message", entry.Message)
	return nil
}
