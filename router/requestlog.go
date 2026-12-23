package router

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/extensions/requestlog"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func setupRequestLogs(engine *gin.Engine) {
	if model.DB == nil {
		return
	}
	service, err := requestlog.New(model.DB, "")
	if err != nil {
		common.SysError(common.LogText("request log initialization failed: %s", err.Error()))
		return
	}
	requestlog.Activate(service)
	service.Register(engine, middleware.RootAuth(), func(c *gin.Context, action, id string) {
		content := "View logs"
		switch action {
		case "request_log.configure":
			content = "Update configuration"
		case "request_log.delete":
			content = "Delete logs"
		}
		model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), action, map[string]any{"request_log_id": id}, &model.AuditAdminInfo{AdminID: c.GetInt("id"), AdminRole: c.GetInt("role")}, nil, c)
	})
}
