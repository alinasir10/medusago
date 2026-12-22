// Package utils mirrors @medusajs/workflow-engine-redis/src/utils:
// RedisDistributedTransactionStorage.
package utils

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/hitkey-io/medusago/packages/core/utils/src/bullmq"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	"github.com/hitkey-io/medusago/packages/core/utils/src/ioredis"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
)

// Job names (JobType) and constants of the storage.
const (
	JobTypeSchedule           = "schedule"
	JobTypeRetry              = "retry"
	JobTypeStepTimeout        = "step_timeout"
	JobTypeTransactionTimeout = "transaction_timeout"

	ThirtyMinutesInMs        = 1000 * 60 * 30
	RepeatableClearerJobID   = "clear-expired-executions"
	CleanerQueueName         = "workflows-cleaner"
	DistributedTransactionKP = "dtrx"
	// defaultTTL mirrors TransactionOrchestrator.DEFAULT_TTL (seconds): the
	// first checkpoint of a flow without async steps expires.
	defaultTTL = 30 * time.Second
)

// getNextIntervalStart mirrors getNextIntervalStart: bullmq job schedulers
// run "every" jobs immediately on creation, unlike the repeatable jobs they
// replace, which waited for the next interval boundary.
func getNextIntervalStart(interval int64) int64 {
	return (time.Now().UnixMilli()/interval + 1) * interval
}

// StorageOptions are the resolved loader registrations.
type StorageOptions struct {
	DB                   dal.Querier
	Client               *ioredis.Client
	WorkerClient         *ioredis.Client
	QueueName            string
	JobQueueName         string
	MainQueueOptions     map[string]any
	MainWorkerOptions    map[string]any
	JobQueueOptions      map[string]any
	JobWorkerOptions     map[string]any
	CleanerQueueOptions  map[string]any
	CleanerWorkerOptions map[string]any
	Logger               *slog.Logger
	IsWorkerMode         bool
	Container            composer.Container
}

// RedisDistributedTransactionStorage mirrors
// RedisDistributedTransactionStorage: checkpoints of the running stored
// transactions under dtrx:<workflowId>:<transactionId>, the
// workflow_execution rows, the scheduled workflows as bullmq job schedulers
// (schedule_<workflowId>) of the job queue and the expired executions
// cleaner (job scheduler clear-expired-executions of workflows-cleaner).
//
// The main queue holds the jobs that resume a stored transaction (retry,
// step_timeout, transaction_timeout); its worker resumes them in this
// instance (workflow-orchestrator-storage-resume.go). Go runs retry steps
// inline and continue after a finished async step in the process that
// runs them, so they only add step timeout jobs.
type RedisDistributedTransactionStorage struct {
	opts          StorageOptions
	queue         *bullmq.Queue
	jobQueue      *bullmq.Queue
	cleanerQueue  *bullmq.Queue
	worker        *bullmq.Worker
	jobWorker     *bullmq.Worker
	cleanerWorker *bullmq.Worker
	logger        *slog.Logger
}

// NewRedisDistributedTransactionStorage mirrors the constructor.
func NewRedisDistributedTransactionStorage(ctx context.Context, opts StorageOptions) *RedisDistributedTransactionStorage {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &RedisDistributedTransactionStorage{opts: opts, logger: logger}
	s.queue = bullmq.NewQueue(ctx, opts.QueueName, opts.Client.Client, bullmq.QueueOptionsFromMap(opts.MainQueueOptions))
	if opts.IsWorkerMode {
		s.jobQueue = bullmq.NewQueue(ctx, opts.JobQueueName, opts.Client.Client, bullmq.QueueOptionsFromMap(opts.JobQueueOptions))
		s.cleanerQueue = bullmq.NewQueue(ctx, CleanerQueueName, opts.Client.Client, bullmq.QueueOptionsFromMap(opts.CleanerQueueOptions))
	}
	return s
}

// OnApplicationStart mirrors onApplicationStart: the repeatable jobs and
// job schedulers of the main queue are removed (schedules of versions
// before 2.6), the workers run, and on the cleaner queue every scheduler
// but clear-expired-executions is removed before it is upserted (every 30
// minutes from the next boundary). Scheduled workflows written by bullmq 5
// (repeatable jobs schedule_<id>) are taken over when the workflows are
// scheduled again at startup (upsertJobScheduler).
func (s *RedisDistributedTransactionStorage) OnApplicationStart(ctx context.Context) error {
	if err := s.removeAllRepeatableJobs(ctx, s.queue, ""); err != nil {
		return err
	}
	if !s.opts.IsWorkerMode {
		return nil
	}
	mw := bullmq.WorkerOptionsFromMap(s.opts.MainWorkerOptions)
	mw.Prefix = s.queue.Prefix()
	mw.Logger = s.logger
	s.worker = bullmq.NewWorker(s.opts.QueueName, s.opts.WorkerClient.Client, s.processMainJob, mw)
	jw := bullmq.WorkerOptionsFromMap(s.opts.JobWorkerOptions)
	jw.Prefix = s.jobQueue.Prefix()
	jw.Logger = s.logger
	s.jobWorker = bullmq.NewWorker(s.opts.JobQueueName, s.opts.WorkerClient.Client, s.processScheduledJob, jw)
	cw := bullmq.WorkerOptionsFromMap(s.opts.CleanerWorkerOptions)
	cw.Prefix = s.cleanerQueue.Prefix()
	cw.Logger = s.logger
	s.cleanerWorker = bullmq.NewWorker(CleanerQueueName, s.opts.WorkerClient.Client, func(ctx context.Context, _ *bullmq.Job) (any, error) {
		return nil, s.ClearExpiredExecutions(ctx)
	}, cw)
	s.worker.Run(ctx)
	s.jobWorker.Run(ctx)
	s.cleanerWorker.Run(ctx)
	if err := s.removeAllRepeatableJobs(ctx, s.cleanerQueue, RepeatableClearerJobID); err != nil {
		return err
	}
	_, err := s.cleanerQueue.UpsertJobScheduler(ctx, RepeatableClearerJobID,
		bullmq.NewObj("every", ThirtyMinutesInMs, "startDate", getNextIntervalStart(ThirtyMinutesInMs)),
		bullmq.JobTemplate{Name: "cleaner", Data: bullmq.NewObj(), Opts: bullmq.NewObj("removeOnComplete", true, "removeOnFail", true)})
	return err
}

// OnApplicationShutdown mirrors onApplicationPrepareShutdown: the workers
// finish their jobs.
func (s *RedisDistributedTransactionStorage) OnApplicationShutdown() {
	if s.worker != nil {
		s.worker.Close()
	}
	if s.jobWorker != nil {
		s.jobWorker.Close()
	}
	if s.cleanerWorker != nil {
		s.cleanerWorker.Close()
	}
}

// removeAllRepeatableJobs mirrors removeAllRepeatableJobs(queue,
// keepJobSchedulerId): every job scheduler or legacy repeatable job but the
// kept one is removed. bullmq 6's getJobSchedulers throws on repeatable jobs
// written by older versions, so the keys are read from the repeat sorted
// set; removing a legacy repeatable job leaves its next run in the delayed
// set, so the pending repeat:* runs (but the kept scheduler's) are removed
// too.
func (s *RedisDistributedTransactionStorage) removeAllRepeatableJobs(ctx context.Context, q *bullmq.Queue, keepJobSchedulerID string) error {
	members, err := s.opts.Client.ZRange(ctx, q.Key("repeat"), 0, -1).Result()
	if err != nil {
		return err
	}
	var keys []string
	for _, k := range members {
		if k != keepJobSchedulerID {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	for _, k := range keys {
		if _, err := q.RemoveJobScheduler(ctx, k); err != nil {
			return err
		}
	}
	keptJobIDPrefix := "repeat:" + keepJobSchedulerID + ":"
	delayed, err := s.opts.Client.ZRange(ctx, q.Key("delayed"), 0, -1).Result()
	if err != nil {
		return err
	}
	for _, id := range delayed {
		if strings.HasPrefix(id, "repeat:") && !strings.HasPrefix(id, keptJobIDPrefix) {
			if _, err := q.Remove(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// processScheduledJob mirrors the job worker: executeScheduledJob(jobId,
// schedulerOptions, new Date(job.timestamp)).
func (s *RedisDistributedTransactionStorage) processScheduledJob(ctx context.Context, job *bullmq.Job) (any, error) {
	data, _ := job.Data.(*bullmq.Obj)
	jobID, _ := mustGet(data, "jobId").(string)
	s.logger.Debug(fmt.Sprintf("executing scheduled job %s from queue %s", jobID, s.opts.JobQueueName))
	scheduledFor := time.UnixMilli(job.Timestamp).UTC().Format("2006-01-02T15:04:05.000Z")
	if options, _ := mustGet(data, "schedulerOptions").(*bullmq.Obj); options == nil || mustGet(options, "concurrency") != "allow" {
		earlier, err := s.hasEarlierActiveExecution(ctx, job, jobID)
		if err != nil {
			return nil, err
		}
		if earlier {
			s.logger.Debug(fmt.Sprintf("Skipping scheduled workflow %s because its previous execution is still running.", jobID))
			return nil, nil
		}
	}
	input := dal.NewRecord()
	input.Set("scheduledFor", scheduledFor)
	_, _, err := composer.RunByID(ctx, s.opts.Container, jobID, input, composer.RunOptions{})
	if err != nil {
		var me *common.MedusaError
		if errors.As(err, &me) && me.Type == common.MedusaErrorTypes.NOT_FOUND && !composer.IsRegisteredWorkflow(jobID) {
			s.logger.Warn(fmt.Sprintf("Tried to execute a scheduled workflow with ID %s that does not exist, removing it from the scheduler.", jobID))
			return nil, s.Remove(jobID)
		}
		return nil, err
	}
	return nil, nil
}

// hasEarlierActiveExecution mirrors hasEarlierActiveExecution: whether another
// run of the same scheduled workflow, started before this one, is active.
func (s *RedisDistributedTransactionStorage) hasEarlierActiveExecution(ctx context.Context, job *bullmq.Job, jobID string) (bool, error) {
	startedAt := func(j *bullmq.Job) int64 {
		if j.ProcessedOn != 0 {
			return j.ProcessedOn
		}
		return j.Timestamp
	}
	active, err := s.jobQueue.GetActive(ctx)
	if err != nil {
		return false, err
	}
	for _, other := range active {
		data, _ := other.Data.(*bullmq.Obj)
		if other.ID == job.ID || data == nil || mustGet(data, "jobId") != jobID {
			continue
		}
		if a, b := startedAt(other), startedAt(job); a < b || a == b && other.ID < job.ID {
			return true, nil
		}
	}
	return false, nil
}

func mustGet(o *bullmq.Obj, k string) any {
	v, _ := o.Get(k)
	return v
}

// Schedule mirrors schedule(jobDefinition, schedulerOptions): the job
// scheduler schedule_<jobId> of the job queue (cron pattern, or interval
// from the next interval boundary), creating "schedule" jobs. A scheduler
// (or a legacy repeatable job) with the same id is overridden.
func (s *RedisDistributedTransactionStorage) Schedule(jobID string, opts composer.SchedulerOptions) error {
	if opts.Cron != "" && opts.Interval != 0 {
		return errors.New("Unable to register a job with both scheduler options interval and cron.")
	}
	if s.jobQueue == nil {
		return nil
	}
	var limit any
	if opts.NumberOfExecutions != nil {
		limit = *opts.NumberOfExecutions
	}
	repeat := bullmq.NewObj("limit", limit)
	if opts.Cron != "" {
		repeat.Set("pattern", opts.Cron)
	} else {
		repeat.Set("every", opts.Interval)
		repeat.Set("startDate", getNextIntervalStart(int64(opts.Interval)))
	}
	_, err := s.jobQueue.UpsertJobScheduler(context.Background(), JobTypeSchedule+"_"+jobID, repeat, bullmq.JobTemplate{
		Name: JobTypeSchedule,
		Data: bullmq.NewObj("jobId", jobID, "schedulerOptions", bullmq.ObjFromMap(opts.Record())),
		Opts: bullmq.NewObj(
			"removeOnComplete", bullmq.NewObj("age", 86400, "count", 1000),
			"removeOnFail", bullmq.NewObj("age", 604800, "count", 5000),
		),
	})
	return err
}

// Remove mirrors remove(jobId): removeJobScheduler(schedule_<jobId>).
func (s *RedisDistributedTransactionStorage) Remove(jobID string) error {
	if s.jobQueue == nil {
		return nil
	}
	_, err := s.jobQueue.RemoveJobScheduler(context.Background(), JobTypeSchedule+"_"+jobID)
	return err
}

// RemoveAll mirrors removeAll.
func (s *RedisDistributedTransactionStorage) RemoveAll(ctx context.Context) error {
	if s.jobQueue == nil {
		return nil
	}
	return s.removeAllRepeatableJobs(ctx, s.jobQueue, "")
}

// KeyName mirrors TransactionOrchestrator.getKeyName("dtrx", workflowId,
// transactionId).
func KeyName(workflowID, transactionID string) string {
	return strings.Join([]string{DistributedTransactionKP, workflowID, transactionID}, ":")
}

var finishedStates = map[string]bool{
	composer.TransactionStateDone: true, composer.TransactionStateFailed: true, composer.TransactionStateReverted: true,
}

// SaveExecution mirrors save(key, checkpoint): the checkpoint
// { errors, flow } is kept in Redis while the transaction runs (set only
// if absent for the first checkpoint of a transaction with a given id) and
// removed when it finishes; the workflow_execution row is upserted.
func (s *RedisDistributedTransactionStorage) SaveExecution(ctx context.Context, row composer.ExecutionRow) error {
	if s.opts.DB != nil {
		if err := upsertExecution(ctx, s.opts.DB, row); err != nil {
			return err
		}
	}
	return s.saveCheckpoint(ctx, row)
}

func (s *RedisDistributedTransactionStorage) saveCheckpoint(ctx context.Context, row composer.ExecutionRow) error {
	key := s.opts.Client.KeyPrefix + KeyName(row.WorkflowID, row.TransactionID)
	if finishedStates[row.State] {
		return s.opts.Client.Unlink(ctx, key).Err()
	}
	var errs any = []any{}
	if c, ok := row.Context.(map[string]any); ok {
		errs = c["errors"]
	}
	checkpoint := dal.NewRecord()
	checkpoint.Set("errors", errs)
	checkpoint.Set("flow", row.Execution)
	b, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	var ttl time.Duration
	if row.State == composer.TransactionStateNotStarted {
		if flow, ok := row.Execution.(map[string]any); ok && flow["hasAsyncSteps"] != true {
			ttl = defaultTTL
		}
	}
	setNX := row.State == composer.TransactionStateNotStarted && !strings.HasPrefix(row.TransactionID, "auto-")
	if setNX {
		ok, err := s.opts.Client.SetNX(ctx, key, string(b), ttl).Result()
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("Transaction already started for transactionId: %s", row.TransactionID)
		}
		return nil
	}
	return s.opts.Client.Set(ctx, key, string(b), ttl).Err()
}

// DeleteExecution mirrors deleteFromDb + the checkpoint removal of a
// finished transaction.
func (s *RedisDistributedTransactionStorage) DeleteExecution(ctx context.Context, workflowID, transactionID, runID string) error {
	if s.opts.DB != nil {
		if _, err := s.opts.DB.Exec(ctx, `delete from "workflow_execution" where "run_id" = $1`, runID); err != nil {
			return dal.MapDBError(err)
		}
	}
	return s.opts.Client.Unlink(ctx, s.opts.Client.KeyPrefix+KeyName(workflowID, transactionID)).Err()
}

// upsertExecution mirrors workflowExecutionService.upsert([{ workflow_id,
// transaction_id, run_id, execution, context, state, retention_time }]).
func upsertExecution(ctx context.Context, db dal.Querier, row composer.ExecutionRow) error {
	execution, err := json.Marshal(row.Execution)
	if err != nil {
		return err
	}
	context_, err := json.Marshal(row.Context)
	if err != nil {
		return err
	}
	var retention any
	if row.RetentionTime != nil {
		retention = *row.RetentionTime
	}
	now := dal.Now()
	_, err = db.Exec(ctx, `insert into "workflow_execution" ("id", "workflow_id", "transaction_id", "run_id", "execution", "context", "state", "retention_time", "created_at", "updated_at")
values ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7, $8, $9, $9)
on conflict ("workflow_id", "transaction_id", "run_id") do update set "execution" = excluded."execution", "context" = excluded."context",
  "state" = excluded."state", "retention_time" = excluded."retention_time", "updated_at" = excluded."updated_at"`,
		common.GenerateEntityID("", "wf_exec"), row.WorkflowID, row.TransactionID, row.RunID, string(execution), string(context_), row.State, retention, now)
	return dal.MapDBError(err)
}

// ClearExpiredExecutions mirrors clearExpiredExecutions.
func (s *RedisDistributedTransactionStorage) ClearExpiredExecutions(ctx context.Context) error {
	_, err := s.opts.DB.Exec(ctx, `delete from "workflow_execution" where "retention_time" is not null
and "updated_at" <= CURRENT_TIMESTAMP - (INTERVAL '1 second' * "retention_time")
and "state" in ('done', 'failed', 'reverted') and "deleted_at" is null`)
	return dal.MapDBError(err)
}
