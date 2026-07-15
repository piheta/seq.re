package main

import (
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	mw "github.com/piheta/apicore/middleware"
	"github.com/piheta/seq.re/config"
	"github.com/piheta/seq.re/internal/features/img"
	"github.com/piheta/seq.re/internal/features/ip"
	"github.com/piheta/seq.re/internal/features/link"
	"github.com/piheta/seq.re/internal/features/paste"
	"github.com/piheta/seq.re/internal/features/secret"
	"github.com/piheta/seq.re/internal/features/seqre"
	"github.com/piheta/seq.re/internal/features/tasks"
	"github.com/piheta/seq.re/internal/features/web"
	"github.com/piheta/seq.re/internal/metrics"
	localmw "github.com/piheta/seq.re/internal/middleware"
	"github.com/piheta/seq.re/internal/shared"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	_ "github.com/piheta/seq.re/docs"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func init() {
	shared.InitValidator()
	config.InitEnv()
	if err := config.ConnectDB(config.GetDataPath() + "/badger"); err != nil {
		log.Fatal(err)
	}

	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		<-c
		slog.Info("Shutting down...")
		_ = config.Close()
		os.Exit(0)
	}()
}

// @Title Seq.re
func main() {
	slog.With("version", version).With("commit", commit).With("date", date).Info("Starting seq.re server")

	mux := http.NewServeMux()

	linkRepo := link.NewLinkRepo(config.DB)
	secretRepo := secret.NewSecretRepo(config.DB)
	imageRepo := img.NewImageRepo(config.DB)
	pasteRepo := paste.NewPasteRepo(config.DB)
	taskListRepo := tasks.NewTaskListRepo(config.DB)

	templateService := shared.NewTemplateService(version, config.Config.ContactEmail)

	ipService := ip.NewIPService()
	linkService := link.NewLinkService(linkRepo)
	secretService := secret.NewSecretService(secretRepo)
	imageService := img.NewImageService(imageRepo, config.GetDataPath()+"/imgs")
	pasteService := paste.NewPasteService(pasteRepo)
	taskListService := tasks.NewTaskListService(taskListRepo)

	imageService.StartCleanupWorker(1 * time.Hour)

	// Register Prometheus collectors
	linkCollector := metrics.NewLinkCollector(linkRepo)
	imageCollector := metrics.NewImageCollector(imageRepo)
	pasteCollector := metrics.NewPasteCollector(pasteRepo)
	secretCollector := metrics.NewSecretCollector(secretRepo)
	taskListCollector := metrics.NewTaskListCollector(taskListRepo)
	prometheus.MustRegister(linkCollector)
	prometheus.MustRegister(imageCollector)
	prometheus.MustRegister(pasteCollector)
	prometheus.MustRegister(secretCollector)
	prometheus.MustRegister(taskListCollector)

	ipHandler := ip.NewIPHandler(ipService)
	linkHandler := link.NewLinkHandler(linkService, templateService)
	secretHandler := secret.NewSecretHandler(secretService, templateService)
	imageHandler := img.NewImageHandler(imageService, templateService)
	pasteHandler := paste.NewPasteHandler(pasteService, templateService)
	taskListHandler := tasks.NewTaskListHandler(taskListService, templateService)
	seqreHandler := seqre.NewSeqreHandler(version, commit, date)
	webHandler := web.NewWebHandler(templateService, version)

	// Static files
	fs := http.FileServer(http.Dir("web/static"))
	mux.Handle("GET /static/", http.StripPrefix("/static/", fs))

	// Web UI routes
	mux.Handle("GET /", mw.Public(webHandler.ServeIndex))
	mux.Handle("GET /tab/url", mw.Public(webHandler.ServeURLTab))
	mux.Handle("GET /tab/image", mw.Public(webHandler.ServeImageTab))
	mux.Handle("GET /tab/secret", mw.Public(webHandler.ServeSecretTab))
	mux.Handle("GET /tab/code", mw.Public(webHandler.ServeCodeTab))
	mux.Handle("GET /tab/ip", mw.Public(webHandler.ServeIPTab))
	mux.Handle("GET /tab/tasks", mw.Public(webHandler.ServeTasksTab))
	mux.Handle("GET /web/detect-ip", mw.Public(webHandler.DetectIP))

	// API routes
	mux.Handle("GET /api/ip", mw.Public(ipHandler.GetPublicIP))
	mux.Handle("GET /api/version", mw.Public(seqreHandler.GetVersion))

	mux.Handle("POST /api/links", localmw.RateLimit(2, 5, mw.Public(linkHandler.CreateLink)))
	mux.Handle("GET /api/links/{short}", localmw.RateLimit(2, 5, mw.Public(linkHandler.GetLinkByShort)))
	mux.Handle("POST /api/links/{short}/onetime", localmw.RateLimit(2, 5, mw.Public(linkHandler.RevealOneTimeLink)))

	mux.Handle("POST /api/secrets", localmw.RateLimit(2, 5, mw.Public(secretHandler.CreateSecret)))
	mux.Handle("GET /s/{short}", localmw.RateLimit(2, 5, mw.Public(secretHandler.GetSecretByShort)))
	mux.Handle("POST /api/secrets/{short}/onetime", localmw.RateLimit(2, 5, mw.Public(secretHandler.RevealOneTimeSecret)))

	mux.Handle("POST /api/images", localmw.RateLimit(2, 5, mw.Public(imageHandler.CreateImage)))
	mux.Handle("GET /i/{short}", localmw.RateLimit(2, 5, mw.Public(imageHandler.GetImageByShort)))
	mux.Handle("POST /api/images/{short}/onetime", localmw.RateLimit(2, 5, mw.Public(imageHandler.RevealOneTimeImage)))

	mux.Handle("POST /api/pastes", localmw.RateLimit(2, 5, mw.Public(pasteHandler.CreatePaste)))
	mux.Handle("GET /p/{short}", localmw.RateLimit(2, 5, mw.Public(pasteHandler.GetPasteByShort)))
	mux.Handle("POST /api/pastes/{short}/onetime", localmw.RateLimit(2, 5, mw.Public(pasteHandler.RevealOneTimePaste)))

	mux.Handle("POST /api/tasks", localmw.RateLimit(2, 5, mw.Public(taskListHandler.CreateTaskList)))
	mux.Handle("GET /api/tasks/{id}", localmw.RateLimit(2, 5, mw.Public(taskListHandler.GetTaskList)))
	mux.Handle("PUT /api/tasks/{id}", localmw.RateLimit(2, 5, mw.Public(taskListHandler.SaveTaskList)))
	mux.Handle("GET /t/{id}", localmw.RateLimit(2, 5, mw.Public(taskListHandler.ServeTasksPage)))

	mux.Handle("GET /{short}", localmw.RateLimit(2, 5, mw.Public(linkHandler.RedirectByShort)))

	mux.Handle("GET /api/metrics", promhttp.Handler())

	server := &http.Server{
		Addr:         ":8080",
		Handler:      mw.SecurityHeaders(localmw.AllowBlobWorkerCSP(mw.RequestLogger(localmw.NewPrometheusMiddleware()(mux)))),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
