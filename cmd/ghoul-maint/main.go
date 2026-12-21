// Command ghoul-maint is the offline maintenance tool for Ghoul deployments.
//
// Currently it only implements the "previews" subcommand, ported from
// chu0119/Pojun@53d480c cmd/pojun-maint/main.go: backfill document preview pages
// (Office/PDF -> page JPEGs) for historical task artifacts without going through
// the Web login. Other Pojun maintenance commands are intentionally not ported.
//
// Usage:
//
//	GHOUL_PG_DSN=... ghoul-maint previews --task <id> --data-dir <dir> [--force]
//	GHOUL_PG_DSN=... ghoul-maint previews --all --data-dir <dir> [--force]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/config"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/docpreview"
)

const usageText = `usage: ghoul-maint previews [--task <id> | --all] [--force] [--data-dir <dir>]

  previews  为历史任务附件补生成 Office/PDF 文档预览页（需要 GHOUL_PG_DSN 或 ARTEX_PG_DSN）
             --task <id>  只处理指定任务
             --all        处理全部有附件的任务
             --force      重新生成已 ready 的预览
             --data-dir   运行数据目录（默认 GHOUL_DATA_DIR / ARTEX_DATA_DIR 或可执行文件旁 data）

其它 pojun-maint 子命令（scan-artifacts / reset-prompts / idscan / bench / library 等）尚未移植。`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}
	cmd := os.Args[1]
	if cmd == "-h" || cmd == "--help" || cmd == "help" {
		fmt.Fprintln(os.Stderr, usageText)
		return
	}
	if cmd != "previews" {
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n%s\n", cmd, usageText)
		os.Exit(2)
	}
	runPreviews(os.Args[2:])
}

func runPreviews(args []string) {
	fs := flag.NewFlagSet("previews", flag.ExitOnError)
	taskID := fs.Int64("task", 0, "previews: 只处理指定任务 ID")
	all := fs.Bool("all", false, "previews: 处理所有任务")
	force := fs.Bool("force", false, "previews: 重新生成已 ready 的预览")
	dataDir := fs.String("data-dir", defaultDataDir(), "运行数据目录")
	_ = fs.Parse(args)

	if (*taskID <= 0 && !*all) || (*taskID > 0 && *all) {
		fail(fmt.Errorf("previews 需要 --task <id> 或 --all（二选一）"))
	}
	if strings.TrimSpace(*dataDir) == "" {
		fail(fmt.Errorf("需要 --data-dir（或设置 GHOUL_DATA_DIR / ARTEX_DATA_DIR）"))
	}
	dsn := envFirst("GHOUL_PG_DSN", "ARTEX_PG_DSN")
	if dsn == "" {
		fail(fmt.Errorf("GHOUL_PG_DSN or ARTEX_PG_DSN is required"))
	}
	pg, err := db.Open(dsn)
	if err != nil {
		fail(fmt.Errorf("连接数据库失败：%w", err))
	}
	defer pg.Close()
	if err := pg.EnsureTaskArtifactsTable(); err != nil {
		fail(fmt.Errorf("建表失败：%w", err))
	}
	generatePreviews(pg, *dataDir, *taskID, *all, *force)
}

// generatePreviews 为历史 Office/PDF 附件补生成取样预览（与 server/artifact_preview.go
// 的落盘路径和状态语义保持一致）。用法：--task <id> 或 --all；--force 重新生成已 ready 的。
func generatePreviews(pg *db.DB, dataDir string, onlyTask int64, all, force bool) {
	soffice, pdftoppm := docpreview.Available()
	fmt.Printf("[previews] LibreOffice/pdftoppm 可用性：soffice=%v pdftoppm=%v\n", soffice, pdftoppm)
	var taskIDs []string
	if onlyTask > 0 {
		taskIDs = []string{strconv.FormatInt(onlyTask, 10)}
	} else if all {
		ids, err := pg.ListArtifactTaskIDs()
		if err != nil {
			fail(err)
		}
		taskIDs = ids
	} else {
		fail(fmt.Errorf("previews 需要 --task <id> 或 --all"))
	}
	totalReady, totalSkip, totalFail := 0, 0, 0
	for _, taskID := range taskIDs {
		list, err := pg.ListTaskArtifacts(taskID)
		if err != nil {
			fmt.Printf("[task %s] 读取附件失败：%v\n", taskID, err)
			continue
		}
		for _, a := range list {
			if !docpreview.Supports(a.Name) {
				continue
			}
			if !force && a.PreviewState == "ready" && a.PreviewPages > 0 {
				totalSkip++
				continue
			}
			src := filepath.Join(dataDir, a.Storage)
			outDir := filepath.Join(dataDir, "tasks", taskID, "artifacts", "previews", strconv.FormatInt(a.ID, 10))
			pages, err := docpreview.Generate(context.Background(), src, outDir, docpreview.DefaultPages)
			if err != nil {
				state := "failed"
				if errors.Is(err, docpreview.ErrSofficeMissing) || errors.Is(err, docpreview.ErrPdftoppmMissing) {
					state = "skipped"
				}
				_ = pg.SetTaskArtifactPreview(a.ID, state, 0, err.Error())
				fmt.Printf("[task %s] #%d %s → %s：%v\n", taskID, a.ID, a.Name, state, err)
				totalFail++
				continue
			}
			_ = pg.SetTaskArtifactPreview(a.ID, "ready", pages, "")
			fmt.Printf("[task %s] #%d %s → ready（%d 页）\n", taskID, a.ID, a.Name, pages)
			totalReady++
		}
	}
	fmt.Printf("\n完成：生成 %d，跳过 %d，失败 %d\n", totalReady, totalSkip, totalFail)
}

func defaultDataDir() string {
	if dir := envFirst("GHOUL_DATA_DIR", "ARTEX_DATA_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(config.BaseDir(), "data")
}

func envFirst(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "[x] %v\n", err)
	os.Exit(1)
}
