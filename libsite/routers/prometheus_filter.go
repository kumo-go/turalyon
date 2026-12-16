package routers

import (
	"fmt"
	"strings"
	"time"

	"github.com/beego/beego/v2/server/web/context"
	"github.com/kumo-go/turalyon/libsite/model"
	"github.com/kumo-go/turalyon/libsite/util"
)

func recordSystemInfo(systemInfo *util.SystemInfo) {
	for i, value := range systemInfo.CpuUsage {
		model.CpuUsage.WithLabelValues(fmt.Sprintf("%d", i)).Set(value)
	}
	model.MemoryUsage.WithLabelValues("memoryUsed").Set(float64(systemInfo.MemoryUsed))
	model.MemoryUsage.WithLabelValues("memoryTotal").Set(float64(systemInfo.MemoryTotal))
}

func PrometheusFilter(ctx *context.Context) {
	method := ctx.Input.Method()
	path := ctx.Input.URL()
	if strings.HasPrefix(path, "/api/metrics") {
		systemInfo, err := util.GetSystemInfo()
		if err == nil {
			recordSystemInfo(systemInfo)
		}
		return
	}

	if strings.HasPrefix(path, "/api") {
		ctx.Input.SetData("startTime", time.Now())
		model.TotalThroughput.Inc()
		model.ApiThroughput.WithLabelValues(path, method).Inc()
	}
}
