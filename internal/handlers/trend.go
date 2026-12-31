package handlers

import (
	"net/http"

	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// GetTrendData handles trend data query.
func GetTrendData(c *gin.Context) {
	subjectID, ok := parseQueryID(c, "subject_id", true)
	if !ok {
		return
	}
	testItemID, ok := parseQueryID(c, "test_item_id", false)
	if !ok {
		return
	}
	dateFrom := c.Query("date_from")
	dateTo := c.Query("date_to")
	if dateFrom != "" && !isValidDate(dateFrom) {
		badRequest(c, "date_from 必须为有效的 YYYY-MM-DD 日期")
		return
	}
	if dateTo != "" && !isValidDate(dateTo) {
		badRequest(c, "date_to 必须为有效的 YYYY-MM-DD 日期")
		return
	}
	if dateFrom != "" && dateTo != "" && dateFrom > dateTo {
		badRequest(c, "date_from 不能晚于 date_to")
		return
	}

	data, err := services.GetTrendData(subjectID, testItemID, dateFrom, dateTo)
	if err != nil {
		serverError(c, err)
		return
	}
	if data == nil {
		data = []services.TrendDataPoint{}
	}

	c.JSON(http.StatusOK, models.Success(data))
}
