// Ported from chu0119/Pojun@53d480c server/server.go (docx-zip batch export)
package server

import (
	"archive/zip"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

func (s *Server) buildFindingReportDocx(f *db.DBFinding, now time.Time) *report.Docx {
	fCopy := *f
	s.attachEvidenceArtifacts([]*db.DBFinding{&fCopy})
	names := s.reportAssetNames([]*db.DBFinding{&fCopy})
	retests, _ := s.m.pg.ListFindingRetests(fCopy.ID)
	customer := ""
	if fCopy.TaskID != nil && *fCopy.TaskID > 0 {
		if task := s.m.ResolveTask(strconv.FormatInt(*fCopy.TaskID, 10)); task != nil {
			customer = s.taskCustomerNames(task)
		}
	}
	return report.BuildFindingDocx(report.FindingDocxInput{
		Finding:        &fCopy,
		GeneratedAt:    now,
		AssetNameMap:   names,
		Retests:        retests,
		Customer:       customer,
		Classification: "内部资料 · 仅限授权方",
		ArtifactImage:  s.artifactImageResolver(map[int64]bool{fCopy.ID: true}, findingTaskIDString(&fCopy), fCopy.ID),
	})
}

func findingTaskIDString(f *db.DBFinding) string {
	if f == nil || f.TaskID == nil {
		return ""
	}
	return strconv.FormatInt(*f.TaskID, 10)
}

// exportFindingsDocxZip 每条漏洞生成独立 .docx 并打包 zip。
func (s *Server) exportFindingsDocxZip(w http.ResponseWriter, r *http.Request, fs []*db.DBFinding, stage, stamp string, now time.Time) {
	for _, f := range fs {
		if f == nil {
			continue
		}
		doc := s.buildFindingReportDocx(f, now)
		fname := findingDocName(f.ID, f.Name)
		docFile := filepath.Join(stage, fname)
		file, err := os.Create(docFile)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if err := doc.Encode(file); err != nil {
			file.Close()
			writeErr(w, 500, err.Error())
			return
		}
		if err := file.Close(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	zipName := fmt.Sprintf("findings-word-%s.zip", stamp)
	zipPath := filepath.Join(stage, zipName)
	if err := zipDocxFiles(stage, zipPath); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	file, err := os.Open(zipPath)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", attachmentDisposition(zipName))
	http.ServeContent(w, r, zipName, now, file)
}

// zipDocxFiles 打包 stage 目录下的 .docx 文件为 zip。
func zipDocxFiles(stage, zipPath string) error {
	zipFile, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer zipFile.Close()
	zw := zip.NewWriter(zipFile)
	defer zw.Close()
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".docx") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(stage, e.Name()))
		if err != nil {
			continue
		}
		f, err := zw.Create(e.Name())
		if err != nil {
			continue
		}
		_, _ = f.Write(data)
	}
	return nil
}
