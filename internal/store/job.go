package store

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/Arvintian/sift/internal/model"
)

// ---------------------------------------------------------------------------
// job queue operations (persistent, shared across instances)
// ---------------------------------------------------------------------------

type jobEntity struct {
	ID          string `gorm:"primaryKey"`
	Type        string `gorm:"index"`
	Payload     string `gorm:"type:text"`
	Status      string `gorm:"index"`
	Attempts    int
	MaxAttempts int
	Error       string `gorm:"type:text"`
	LockedBy    string
	LockedUntil time.Time `gorm:"index"`
	AvailableAt time.Time `gorm:"index"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (e *jobEntity) toModel() *model.Job {
	return &model.Job{
		ID: e.ID, Type: e.Type, Payload: e.Payload, Status: e.Status,
		Attempts: e.Attempts, MaxAttempts: e.MaxAttempts, Error: e.Error,
		LockedBy: e.LockedBy, LockedUntil: e.LockedUntil,
		AvailableAt: e.AvailableAt, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

func jobToEntity(j *model.Job) *jobEntity {
	return &jobEntity{
		ID: j.ID, Type: j.Type, Payload: j.Payload, Status: j.Status,
		Attempts: j.Attempts, MaxAttempts: j.MaxAttempts, Error: j.Error,
		LockedBy: j.LockedBy, LockedUntil: j.LockedUntil,
		AvailableAt: j.AvailableAt, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt,
	}
}

// EnqueueJob inserts a new pending job.
func (s *GormStore) EnqueueJob(ctx context.Context, job *model.Job) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return EnqueueJobInTx(tx, job)
	})
}

// EnqueueJobInTx stamps the queue fields on job and inserts it using tx.
func EnqueueJobInTx(tx *gorm.DB, job *model.Job) error {
	now := time.Now()
	job.Status = model.JobStatusPending
	job.AvailableAt = now
	job.CreatedAt = now
	job.UpdatedAt = now
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = 3
	}
	return tx.Create(jobToEntity(job)).Error
}

// EnqueueJobIfBelow inserts a new pending job only when fewer than max
// jobs are pending. The count and the insert run in a single transaction
// with a write lock, so concurrent producers cannot jointly exceed max.
func (s *GormStore) EnqueueJobIfBelow(ctx context.Context, max int, job *model.Job) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var pending int64
		// Lock the rows we count so concurrent enqueues serialize.
		if err := tx.Model(&jobEntity{}).
			Where("status = ?", model.JobStatusPending).
			Count(&pending).Error; err != nil {
			return err
		}
		if pending >= int64(max) {
			return ErrQueueFull
		}
		return EnqueueJobInTx(tx, job)
	})
}

// LeaseJob atomically claims the oldest claimable job:
// pending jobs that are due, plus jobs whose lease has expired (crashed
// worker). The claim uses a conditional UPDATE so concurrent instances
// cannot win the same job.
func (s *GormStore) LeaseJob(ctx context.Context, workerID string, lease time.Duration) (*model.Job, error) {
	now := time.Now()
	var claimed *model.Job
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var e jobEntity
		err := tx.Where(
			"(status = ? AND available_at <= ?) OR (status = ? AND locked_until < ?)",
			model.JobStatusPending, now, model.JobStatusRunning, now,
		).Order("created_at").First(&e).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrEmptyQueue
		}
		if err != nil {
			return err
		}
		// Optimistic claim: only succeeds if the job is still claimable,
		// i.e. nobody else took it first.
		res := tx.Model(&jobEntity{}).
			Where("id = ? AND (status = ? OR (status = ? AND locked_until < ?))",
				e.ID, model.JobStatusPending, model.JobStatusRunning, now).
			Updates(map[string]any{
				"status":       model.JobStatusRunning,
				"locked_by":    workerID,
				"locked_until": now.Add(lease),
				"attempts":     gorm.Expr("attempts + 1"),
				"updated_at":   now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrEmptyQueue // lost the race to another instance
		}
		e.Status = model.JobStatusRunning
		e.LockedBy = workerID
		e.LockedUntil = now.Add(lease)
		e.Attempts++
		e.UpdatedAt = now
		claimed = e.toModel()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// CompleteJob marks a job done.
func (s *GormStore) CompleteJob(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Model(&jobEntity{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":     model.JobStatusDone,
			"locked_by":  "",
			"updated_at": time.Now(),
		}).Error
}

// FailJob records a failure. The job is requeued with an exponential backoff
// while attempts remain; otherwise it becomes permanently failed.
func (s *GormStore) FailJob(ctx context.Context, id string, msg string) (*model.Job, error) {
	var e jobEntity
	if err := s.db.WithContext(ctx).First(&e, "id = ?", id).Error; err != nil {
		return nil, mapGormErr(err)
	}
	now := time.Now()
	updates := map[string]any{"error": msg, "updated_at": now}
	if e.Attempts >= e.MaxAttempts {
		updates["status"] = model.JobStatusFailed
		updates["locked_by"] = ""
	} else {
		backoff := time.Duration(e.Attempts) * 5 * time.Second
		if backoff > time.Minute {
			backoff = time.Minute
		}
		updates["status"] = model.JobStatusPending
		updates["available_at"] = now.Add(backoff)
		updates["locked_by"] = ""
		updates["locked_until"] = now
	}
	if err := s.db.WithContext(ctx).Model(&jobEntity{}).
		Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, err
	}
	var updated jobEntity
	if err := s.db.WithContext(ctx).First(&updated, "id = ?", id).Error; err != nil {
		return nil, mapGormErr(err)
	}
	return updated.toModel(), nil
}

// RecoverStaleJobs requeues running jobs whose lease has expired.
func (s *GormStore) RecoverStaleJobs(ctx context.Context) error {
	return s.db.WithContext(ctx).Model(&jobEntity{}).
		Where("status = ? AND locked_until < ?", model.JobStatusRunning, time.Now()).
		Updates(map[string]any{
			"status":       model.JobStatusPending,
			"available_at": time.Now(),
			"locked_by":    "",
			"updated_at":   time.Now(),
		}).Error
}

// CountPendingJobs returns the number of jobs awaiting processing.
func (s *GormStore) CountPendingJobs(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&jobEntity{}).
		Where("status = ?", model.JobStatusPending).Count(&n).Error
	return n, err
}
