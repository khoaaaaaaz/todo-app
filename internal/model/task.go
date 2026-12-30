package model

import (
	"fmt"
	"strings"
	"time"
)

const DateLayout = "2006-01-02"

type Status string

const (
	StatusNew        Status = "New"
	StatusInProgress Status = "In Progress"
	StatusWaiting    Status = "Waiting"
	StatusPending    Status = "Pending"
	StatusDone       Status = "Done"
	StatusCancel     Status = "Cancel"
)

func AllStatus() []Status {
	return []Status{
		StatusNew,
		StatusInProgress,
		StatusWaiting,
		StatusPending,
		StatusDone,
		StatusCancel,
	}
}

func (s Status) IsValid() bool {
	for _, valid := range AllStatus() {
		if s == valid {
			return true
		}
	}
	return false
}

type Task struct {
	ID          string `json:"id"`
	Date        string `json:"date"`
	Requester   string `json:"requester"`
	Department  string `json:"department"`
	Module      string `json:"module"`
	Summary     string `json:"summary"`
	Detail      string `json:"detail"`
	Status      Status `json:"status"`
	PIC         string `json:"pic"`
	UpdatedDate string `json:"updated_date"`
	CreatedBy   string `json:"created_by"`
	Version     int    `json:"version"`
}

func (t Task) Validate() error {
	if _, err := time.Parse(DateLayout, t.Date); err != nil {
		return fmt.Errorf("%w: ngày %q không hợp lệ (cần định dạng YYYY-MM-DD)", ErrInvalidInput, t.Date)
	}

	if strings.TrimSpace(t.Summary) == "" {
		return fmt.Errorf("%w: Summary không được để trống", ErrInvalidInput)
	}

	if !t.Status.IsValid() {
		return fmt.Errorf("%w: trạng thái %q không hợp lệ", ErrInvalidInput, t.Status)
	}
	return nil
}

func NewID(date string, seq int) (string, error) {
	parsed, err := time.Parse(DateLayout, date)
	if err != nil {
		return "", fmt.Errorf("%w: ngày %q không hợp lệ (cần định dạng YYYY-MM-DD)", ErrInvalidInput, date)
	}
	if seq < 1 {
		return "", fmt.Errorf("%w: số thứ tự %d phải lớn hơn hoặc bằng 1", ErrInvalidInput, seq)
	}
	if seq > 999 {
		return "", fmt.Errorf("%w: số thứ tự %d vượt quá 999", ErrLimit, seq)
	}
	return fmt.Sprintf("%s.%03d", parsed.Format("2006.01.02"), seq), nil
}
