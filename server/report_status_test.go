package server

import "testing"

func TestPausedTaskReportStatus(t *testing.T) {
	dto := &TaskDTO{Status: "paused", RunWindowStatus: "closed"}
	setPausedTaskReportStatus(dto, 2)
	if dto.ReportStatus != "writing" {
		t.Fatalf("writing=%q", dto.ReportStatus)
	}
	setPausedTaskReportStatus(dto, 0)
	if dto.ReportStatus != "complete" {
		t.Fatalf("complete=%q", dto.ReportStatus)
	}
	dto2 := &TaskDTO{Status: "running", RunWindowStatus: "closed"}
	setPausedTaskReportStatus(dto2, 0)
	if dto2.ReportStatus != "" {
		t.Fatalf("non-paused got %q", dto2.ReportStatus)
	}
}
