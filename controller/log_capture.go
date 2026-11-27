package controller

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type testR2CaptureRequest struct {
	Endpoint        string `json:"endpoint"`
	Bucket          string `json:"bucket"`
	Region          string `json:"region"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

type pruneR2CaptureRequest struct {
	Mode string `json:"mode"`
}

// GetLogPayloadCapture downloads and decompresses a stored R2 request/response
// payload archive for an admin viewing usage logs.
func GetLogPayloadCapture(c *gin.Context) {
	requestID := strings.TrimSpace(c.Query("request_id"))
	logID, _ := strconv.Atoi(strings.TrimSpace(c.Query("log_id")))
	if requestID == "" && logID <= 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "request_id or log_id is required",
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()

	archive, rec, err := service.FetchCapturedPayload(ctx, requestID, logID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && rec == nil) {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"found": false,
			},
		})
		return
	}
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"found":   true,
			"meta":    rec,
			"archive": archive,
		},
	})
}

// GetR2CaptureStats returns current object count, raw/compressed bytes, and
// configured storage-budget utilization.
func GetR2CaptureStats(c *gin.Context) {
	stats, err := model.GetRelayPayloadCaptureStats()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	setting := operation_setting.GetR2CaptureSetting()
	maxBytes := setting.MaxStorageBytes()
	usagePercent := 0.0
	if maxBytes > 0 {
		usagePercent = float64(stats.TotalCompressedBytes) * 100 / float64(maxBytes)
		if usagePercent > 100 {
			usagePercent = 100
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"object_count":           stats.ObjectCount,
			"total_compressed_bytes": stats.TotalCompressedBytes,
			"total_raw_bytes":        stats.TotalRawBytes,
			"max_storage_mb":         setting.MaxStorageMB,
			"max_storage_bytes":      maxBytes,
			"usage_percent":          usagePercent,
			"enabled":                setting.Enabled,
			"ready":                  setting.IsReady(),
		},
	})
}

// TestR2CaptureConnection verifies bucket connectivity with saved or supplied
// Cloudflare R2 S3 credentials.
func TestR2CaptureConnection(c *gin.Context) {
	var req testR2CaptureRequest
	_ = c.ShouldBindJSON(&req)

	cfg := operation_setting.GetR2CaptureSetting()
	if strings.TrimSpace(req.Endpoint) != "" {
		cfg.Endpoint = strings.TrimRight(strings.TrimSpace(req.Endpoint), "/")
	}
	if strings.TrimSpace(req.Bucket) != "" {
		cfg.Bucket = strings.TrimSpace(req.Bucket)
	}
	if strings.TrimSpace(req.Region) != "" {
		cfg.Region = strings.TrimSpace(req.Region)
	}
	if strings.TrimSpace(req.AccessKeyID) != "" {
		cfg.AccessKeyID = strings.TrimSpace(req.AccessKeyID)
	}
	if strings.TrimSpace(req.SecretAccessKey) != "" {
		cfg.SecretAccessKey = strings.TrimSpace(req.SecretAccessKey)
	}

	client, err := service.NewR2S3Client(cfg)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	if err := client.HeadBucket(ctx); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "R2 connection successful",
	})
}

// PruneR2CaptureStorage deletes oldest R2 archives to fit budget or purges all
// archived objects when mode == "all".
func PruneR2CaptureStorage(c *gin.Context) {
	var req pruneR2CaptureRequest
	_ = c.ShouldBindJSON(&req)
	mode := strings.ToLower(strings.TrimSpace(c.DefaultQuery("mode", req.Mode)))

	setting := operation_setting.GetR2CaptureSetting()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	var (
		deleted int
		freed   int64
		err     error
	)
	if mode == "all" {
		deleted, freed, err = service.PurgeAllR2Captures(ctx, nil, setting)
	} else {
		deleted, freed, err = service.EnforceR2StorageBudget(ctx, nil, setting, true)
	}
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	stats, _ := model.GetRelayPayloadCaptureStats()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"deleted":                deleted,
			"freed_bytes":            freed,
			"object_count":           stats.ObjectCount,
			"total_compressed_bytes": stats.TotalCompressedBytes,
			"total_raw_bytes":        stats.TotalRawBytes,
		},
	})
}
