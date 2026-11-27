package model

import (
	"gorm.io/gorm/clause"
)

// RelayPayloadCapture indexes Zstd-compressed request/response archives stored
// in Cloudflare R2 while keeping MySQL rows tiny (~160 bytes) and enforcing the
// configured rolling storage budget.
type RelayPayloadCapture struct {
	ID              int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	RequestID       string `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserID          int    `json:"user_id" gorm:"index"`
	TokenID         int    `json:"token_id" gorm:"index"`
	ChannelID       int    `json:"channel_id" gorm:"index"`
	ModelName       string `json:"model_name" gorm:"type:varchar(128)"`
	HTTPStatus      int    `json:"http_status"`
	IsStream        bool   `json:"is_stream"`
	ObjectKey       string `json:"object_key" gorm:"type:varchar(255)"`
	RawBytes        int64  `json:"raw_bytes"`
	CompressedBytes int64  `json:"compressed_bytes"`
	Truncated       bool   `json:"truncated"`
	CreatedAt       int64  `json:"created_at" gorm:"bigint;index"`
}

type RelayPayloadCaptureStats struct {
	ObjectCount          int64 `json:"object_count"`
	TotalCompressedBytes int64 `json:"total_compressed_bytes"`
	TotalRawBytes        int64 `json:"total_raw_bytes"`
}

func UpsertRelayPayloadCapture(record *RelayPayloadCapture) error {
	if DB == nil || record == nil || record.RequestID == "" {
		return nil
	}
	return DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "request_id"}},
		UpdateAll: true,
	}).Create(record).Error
}

func GetRelayPayloadCaptureByRequestID(requestID string) (*RelayPayloadCapture, error) {
	if DB == nil || requestID == "" {
		return nil, nil
	}
	var rec RelayPayloadCapture
	if err := DB.Where("request_id = ?", requestID).First(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

func GetRelayPayloadCaptureByLogID(logID int) (*RelayPayloadCapture, error) {
	if LOG_DB == nil || DB == nil || logID <= 0 {
		return nil, nil
	}
	var entry struct {
		RequestId string
	}
	if err := LOG_DB.Table("logs").Select("request_id").Where("id = ?", logID).First(&entry).Error; err != nil {
		return nil, err
	}
	if entry.RequestId == "" {
		return nil, nil
	}
	return GetRelayPayloadCaptureByRequestID(entry.RequestId)
}

func GetRelayPayloadCaptureStats() (RelayPayloadCaptureStats, error) {
	var stats RelayPayloadCaptureStats
	if DB == nil {
		return stats, nil
	}
	err := DB.Model(&RelayPayloadCapture{}).
		Select("COUNT(*) AS object_count, COALESCE(SUM(compressed_bytes), 0) AS total_compressed_bytes, COALESCE(SUM(raw_bytes), 0) AS total_raw_bytes").
		Scan(&stats).Error
	return stats, err
}

func ListOldestRelayPayloadCaptures(limit int) ([]RelayPayloadCapture, error) {
	if DB == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 200
	}
	var records []RelayPayloadCapture
	err := DB.Order("created_at ASC, id ASC").Limit(limit).Find(&records).Error
	return records, err
}

func DeleteRelayPayloadCapturesByIDs(ids []int64) error {
	if DB == nil || len(ids) == 0 {
		return nil
	}
	return DB.Where("id IN ?", ids).Delete(&RelayPayloadCapture{}).Error
}
