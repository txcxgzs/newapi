package model

import (
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ChannelKeyPerfMetric stores hourly request/success/latency aggregates per
// (channel_id, key_index) so multi-key management can display per-key health
// and 24-sample status strips matching the model square UI.
type ChannelKeyPerfMetric struct {
	Id             int   `json:"id" gorm:"primaryKey"`
	ChannelId      int   `json:"channel_id" gorm:"not null;uniqueIndex:idx_ck_perf_chan_key_bucket,priority:1;index:idx_ck_perf_chan"`
	KeyIndex       int   `json:"key_index" gorm:"not null;uniqueIndex:idx_ck_perf_chan_key_bucket,priority:2"`
	BucketTs       int64 `json:"bucket_ts" gorm:"not null;uniqueIndex:idx_ck_perf_chan_key_bucket,priority:3;index:idx_ck_perf_bucket"`
	RequestCount   int64 `json:"request_count" gorm:"default:0"`
	SuccessCount   int64 `json:"success_count" gorm:"default:0"`
	TotalLatencyMs int64 `json:"total_latency_ms" gorm:"default:0"`
}

func (ChannelKeyPerfMetric) TableName() string {
	return "channel_key_perf_metrics"
}

// ChannelKeySuccessPoint represents one bucket in a key's health strip.
type ChannelKeySuccessPoint struct {
	Ts           int64   `json:"ts"`
	SuccessRate  float64 `json:"success_rate"`
	RequestCount int64   `json:"request_count"`
	SuccessCount int64   `json:"success_count"`
}

// ChannelKeyPerfSummary summarizes a single key's recent performance and strip.
type ChannelKeyPerfSummary struct {
	KeyIndex            int                      `json:"key_index"`
	RequestCount        int64                    `json:"request_count"`
	SuccessCount        int64                    `json:"success_count"`
	SuccessRate         float64                  `json:"success_rate"` // 0..100, or -1 if no samples
	AvgLatencyMs        float64                  `json:"avg_latency_ms"`
	ConsecutiveFails    int                      `json:"consecutive_fails"`
	RecentSuccessSeries []ChannelKeySuccessPoint `json:"recent_success_series"`
}

const channelKeyBucketSeconds int64 = 3600

// UpsertChannelKeyPerfMetric atomically increments counters for one hourly bucket.
func UpsertChannelKeyPerfMetric(metric *ChannelKeyPerfMetric) error {
	if DB == nil || metric == nil || metric.ChannelId <= 0 || metric.KeyIndex < 0 || metric.RequestCount == 0 {
		return nil
	}
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "channel_id"},
			{Name: "key_index"},
			{Name: "bucket_ts"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"request_count":    gorm.Expr("channel_key_perf_metrics.request_count + ?", metric.RequestCount),
			"success_count":    gorm.Expr("channel_key_perf_metrics.success_count + ?", metric.SuccessCount),
			"total_latency_ms": gorm.Expr("channel_key_perf_metrics.total_latency_ms + ?", metric.TotalLatencyMs),
		}),
	}).Create(metric).Error
}

// RecordChannelKeyPerfOutcome records a single attempt outcome asynchronously.
func RecordChannelKeyPerfOutcome(channelId int, keyIndex int, success bool, latencyMs int64) {
	if DB == nil || channelId <= 0 || keyIndex < 0 {
		return
	}
	nowUnix := time.Now().Unix()
	bucketTs := nowUnix - (nowUnix % channelKeyBucketSeconds)
	if latencyMs < 0 {
		latencyMs = 0
	}
	var okCount int64
	if success {
		okCount = 1
	}
	metric := &ChannelKeyPerfMetric{
		ChannelId:      channelId,
		KeyIndex:       keyIndex,
		BucketTs:       bucketTs,
		RequestCount:   1,
		SuccessCount:   okCount,
		TotalLatencyMs: latencyMs,
	}
	gopool.Go(func() {
		if err := UpsertChannelKeyPerfMetric(metric); err != nil {
			common.SysLog(common.LogText("failed to record channel key perf metric: channel_id=%d, key_index=%d, error=%v", channelId, keyIndex, err))
		}
	})
}

// RecordChannelKeyPerfOutcomeSync records an outcome synchronously (for active key probes and tests).
func RecordChannelKeyPerfOutcomeSync(channelId int, keyIndex int, success bool, latencyMs int64) {
	if DB == nil || channelId <= 0 || keyIndex < 0 {
		return
	}
	nowUnix := time.Now().Unix()
	bucketTs := nowUnix - (nowUnix % channelKeyBucketSeconds)
	if latencyMs < 0 {
		latencyMs = 0
	}
	var okCount int64
	if success {
		okCount = 1
	}
	_ = UpsertChannelKeyPerfMetric(&ChannelKeyPerfMetric{
		ChannelId:      channelId,
		KeyIndex:       keyIndex,
		BucketTs:       bucketTs,
		RequestCount:   1,
		SuccessCount:   okCount,
		TotalLatencyMs: latencyMs,
	})
}

// GetChannelKeyPerfSummaries aggregates 24h (or custom hours) success rates,
// average latencies, and up to 24 recent non-empty hourly buckets per key.
func GetChannelKeyPerfSummaries(channelId int, hours int) map[int]ChannelKeyPerfSummary {
	result := make(map[int]ChannelKeyPerfSummary)
	if DB == nil || channelId <= 0 {
		return result
	}
	if hours <= 0 {
		hours = 24
	}
	now := time.Now()
	endTs := now.Unix()
	startTs := now.Add(-time.Duration(hours) * time.Hour).Unix()
	startTs -= startTs % channelKeyBucketSeconds
	historyStartTs := now.Add(-7 * 24 * time.Hour).Unix()
	historyStartTs -= historyStartTs % channelKeyBucketSeconds

	var rows []ChannelKeyPerfMetric
	if err := DB.Model(&ChannelKeyPerfMetric{}).
		Where("channel_id = ? AND bucket_ts >= ? AND bucket_ts <= ? AND request_count > 0", channelId, historyStartTs, endTs).
		Order("bucket_ts ASC").
		Find(&rows).Error; err != nil {
		return result
	}

	type acc struct {
		reqCount int64
		okCount  int64
		latMs    int64
		series   []ChannelKeySuccessPoint
	}
	byKey := make(map[int]*acc)
	for _, row := range rows {
		item, exists := byKey[row.KeyIndex]
		if !exists {
			item = &acc{}
			byKey[row.KeyIndex] = item
		}
		if row.BucketTs >= startTs {
			item.reqCount += row.RequestCount
			item.okCount += row.SuccessCount
			item.latMs += row.TotalLatencyMs
		}
		rate := 0.0
		if row.RequestCount > 0 {
			rate = float64(row.SuccessCount) * 100.0 / float64(row.RequestCount)
		}
		item.series = append(item.series, ChannelKeySuccessPoint{
			Ts:           row.BucketTs,
			SuccessRate:  rate,
			RequestCount: row.RequestCount,
			SuccessCount: row.SuccessCount,
		})
	}

	for keyIdx, item := range byKey {
		sort.Slice(item.series, func(i, j int) bool {
			return item.series[i].Ts < item.series[j].Ts
		})
		if len(item.series) > 24 {
			item.series = item.series[len(item.series)-24:]
		}
		rate := -1.0
		avgLat := 0.0
		if item.reqCount > 0 {
			rate = float64(item.okCount) * 100.0 / float64(item.reqCount)
			avgLat = float64(item.latMs) / float64(item.reqCount)
		}
		result[keyIdx] = ChannelKeyPerfSummary{
			KeyIndex:            keyIdx,
			RequestCount:        item.reqCount,
			SuccessCount:        item.okCount,
			SuccessRate:         rate,
			AvgLatencyMs:        avgLat,
			ConsecutiveFails:    GetMultiKeyConsecutiveFails(channelId, keyIdx),
			RecentSuccessSeries: item.series,
		}
	}
	return result
}
