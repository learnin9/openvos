package api

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/telephony"
	"openvos/internal/validation"
)

const exportTTL = 24 * time.Hour

type callExport struct {
	ID       uint64    `json:"id,string"`
	State    string    `json:"state"`
	Rows     uint64    `json:"rows"`
	Error    string    `json:"error,omitempty"`
	FileName string    `json:"fileName,omitempty"`
	Format   string    `json:"format"`
	Scope    string    `json:"scope"`
	Account  string    `json:"accountId"`
	Period   string    `json:"period"`
	Created  time.Time `json:"createdAt"`
	finished time.Time
	filter   callFilter
	path     string
}

type callExports struct {
	mu    sync.Mutex
	next  uint64
	jobs  map[uint64]callExport
	queue chan uint64
	done  chan struct{}
	ctx   context.Context
	db    *gorm.DB
	log   *zap.Logger
}

func newCallExports(ctx context.Context, db *gorm.DB, log *zap.Logger) *callExports {
	e := &callExports{ctx: ctx, db: db, log: log, next: uint64(time.Now().UnixMicro()), jobs: make(map[uint64]callExport),
		queue: make(chan uint64, 4), done: make(chan struct{})}
	go e.run()
	return e
}

func (e *callExports) run() {
	ticker := time.NewTicker(10 * time.Minute)
	defer close(e.done)
	defer ticker.Stop()
	defer e.cleanup(true)
	for e.ctx.Err() == nil {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			e.cleanup(false)
		case id := <-e.queue:
			e.generate(id)
		}
	}
}

func (e *callExports) cleanup(all bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, job := range e.jobs {
		if all || (!job.finished.IsZero() && time.Since(job.finished) >= exportTTL) {
			if job.path != "" {
				if err := os.RemoveAll(filepath.Dir(job.path)); err != nil {
					e.log.Warn("清理话单导出目录失败", zap.Error(err))
				}
			}
			delete(e.jobs, id)
		}
	}
}

func (s server) createCallExport(c *gin.Context) {
	f, err := parseCallFilter(c)
	if err != nil {
		s.failure(c, err)
		return
	}
	var input struct {
		Format    string `json:"format"`
		StartDate string `json:"startDate"`
		EndDate   string `json:"endDate"`
	}
	if !decode(c, &input) {
		return
	}
	if input.Format != "csv" && input.Format != "pdf" {
		s.failure(c, validation.Error("请选择 CSV 或 PDF"))
		return
	}
	period, err := f.exportPeriod(input.StartDate, input.EndDate)
	if err != nil {
		s.failure(c, err)
		return
	}
	scope, accountID := "carrier", f.carrierAccount
	if f.customer != "" {
		scope, accountID = "customer", f.customer
	} else if f.carrierAccount == "" || f.carrierAccount == "unassigned" {
		s.failure(c, validation.Error("导出前请选择一个客户账户或运营商结算账户"))
		return
	}
	e := s.exports
	if e == nil || e.ctx.Err() != nil {
		c.JSON(503, gin.H{"error": "话单导出服务暂不可用"})
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.queue) == cap(e.queue) || len(e.jobs) >= 32 {
		c.JSON(429, gin.H{"error": "导出队列或保留文件已满，请稍后再试"})
		return
	}
	e.next++
	job := callExport{ID: e.next, State: "queued", Created: time.Now().UTC(), Format: input.Format, Period: period, Scope: scope, Account: accountID, filter: f}
	e.jobs[job.ID] = job
	e.queue <- job.ID
	c.JSON(http.StatusAccepted, job)
}

func (f *callFilter) exportPeriod(startDate, endDate string) (string, error) {
	if startDate == "" && endDate == "" {
		if f.clockRange {
			return f.from.Format(time.DateTime) + "~" + f.until.Add(-time.Second).Format(time.DateTime), nil
		}
		if f.month != "" {
			return f.month, nil
		}
		return f.from.Format(time.DateOnly), nil
	}
	if startDate == "" || endDate == "" {
		return "", validation.Error("请选择开始日期和结束日期")
	}
	start, startErr := time.ParseInLocation(time.DateOnly, startDate, telephony.CallTimeZone)
	end, endErr := time.ParseInLocation(time.DateOnly, endDate, telephony.CallTimeZone)
	if startErr != nil || endErr != nil {
		return "", validation.Error("请选择有效的导出日期")
	}
	if err := f.setRange(start, end, end.AddDate(0, 0, 1)); err != nil {
		return "", err
	}
	if start.Equal(end) {
		return startDate, nil
	}
	return startDate + "~" + endDate, nil
}

func (s server) listCallExports(c *gin.Context) {
	items := make([]callExport, 0)
	if s.exports != nil {
		s.exports.mu.Lock()
		for _, job := range s.exports.jobs {
			items = append(items, job)
		}
		s.exports.mu.Unlock()
		sort.Slice(items, func(i, j int) bool { return items[i].ID > items[j].ID })
	}
	c.JSON(http.StatusOK, items)
}

func (s server) downloadCallExport(c *gin.Context) {
	e := s.exports
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if e == nil || err != nil {
		c.Status(404)
		return
	}
	e.mu.Lock()
	job, ok := e.jobs[id]
	var file *os.File
	if ok && job.State == "ready" {
		file, err = os.Open(job.path)
	}
	e.mu.Unlock()
	if file == nil || err != nil {
		c.Status(404)
		return
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		s.failure(c, err)
		return
	}
	// 下载已生成的文件，支持 Range 续传，不受生成请求的 HTTP 写入时限约束。
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})
	c.Header("Content-Disposition", "attachment; filename="+job.FileName)
	http.ServeContent(c.Writer, c.Request, job.FileName, stat.ModTime(), file)
}

func (e *callExports) generate(id uint64) {
	e.mu.Lock()
	job := e.jobs[id]
	job.State = "running"
	e.jobs[id] = job
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(e.ctx, 2*time.Hour)
	defer cancel()
	dir, err := os.MkdirTemp("", "openvos-cdr-")
	if err == nil {
		job.path, err = e.write(ctx, job, dir)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	job.Rows = e.jobs[id].Rows
	job.finished = time.Now()
	if err != nil {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		job.State = "failed"
		job.Error = "生成失败，请检查导出配置、数据库或磁盘空间后重试"
		if errors.Is(err, errPDFFont) {
			job.Error = errPDFFont.Error()
		}
		e.log.Error("生成话单导出失败", zap.Uint64("job", id), zap.Error(err))
	} else {
		job.State = "ready"
		period := strings.ReplaceAll(strings.ReplaceAll(job.Period, ":", ""), " ", "_")
		job.FileName = fmt.Sprintf("openvos-%s-%s-%s-%d%s", job.Scope, job.Account, period, job.ID, filepath.Ext(job.path))
	}
	e.jobs[id] = job
}

type reportWriter interface {
	write([]string) error
	finish() (string, error)
	close()
}

type csvReport struct {
	file   *os.File
	writer *csv.Writer
}

func newCSVReport(dir string, headers []string) (*csvReport, error) {
	file, err := os.OpenFile(filepath.Join(dir, "calls.csv"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	r := &csvReport{file: file, writer: csv.NewWriter(file)}
	if _, err = io.WriteString(file, "\ufeff"); err == nil {
		err = r.writer.Write(headers)
	}
	if err != nil {
		r.close()
	}
	return r, err
}

func (r *csvReport) write(row []string) error {
	for i := range row {
		row[i] = csvText(row[i])
	}
	return r.writer.Write(row)
}

func (r *csvReport) finish() (string, error) {
	r.writer.Flush()
	return r.file.Name(), errors.Join(r.writer.Error(), r.file.Close())
}

func (r *csvReport) close() { _ = r.file.Close() }

func (e *callExports) write(ctx context.Context, job callExport, dir string) (string, error) {
	headers := reportHeaders(job.Scope)
	var report reportWriter
	var err error
	if job.Format == "pdf" {
		report, err = newPDFReport(dir, job, headers)
	} else {
		report, err = newCSVReport(dir, headers)
	}
	if err != nil {
		return "", err
	}
	defer report.close()
	var written uint64
	err = e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		source, err := job.filter.source(tx)
		if err != nil {
			return err
		}
		var before uint64
		for {
			rows, err := source.rows(tx, before, 2000, false)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := report.write(reportRow(row, job.Scope)); err != nil {
					return err
				}
				before = row.ID
			}
			written += uint64(len(rows))
			e.mu.Lock()
			item := e.jobs[job.ID]
			item.Rows = written
			e.jobs[job.ID] = item
			e.mu.Unlock()
			if len(rows) < 2000 {
				return nil
			}
		}
	}, &callReadOnly)
	if err != nil {
		return "", fmt.Errorf("读取和写入话单: %w", err)
	}
	return report.finish()
}
