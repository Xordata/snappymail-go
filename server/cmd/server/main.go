package main

import (
	"flag"
	"log"
	"path/filepath"
	"net/http"
	"strings"

	"smgo/internal/api"
	"smgo/internal/assets"
	"smgo/internal/config"
	"smgo/internal/smimex"
)

func main() {
	dataDir := flag.String("data", `U:\AISess\snappymail-port\prod-data\_data_\_default_`, "path to _data_/_default_ dir")
	staticRoot := flag.String("static", `U:\AISess\snappymail`, "release document root")
	listen := flag.String("listen", "127.0.0.1:18090", "listen address")
	hostOverride := flag.String("host-override", "", "rewrite domain host 'localhost' to this value (local testing)")
	flag.Parse()

	cfg, err := config.Load(*dataDir)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	doms, err := config.LoadDomains(*dataDir)
	if err != nil {
		log.Fatalf("domains: %v", err)
	}
	ass, err := assets.New(*staticRoot)
	if err != nil {
		log.Fatalf("assets: %v", err)
	}
	ass.Plugins = assets.LoadKnownPlugins(*dataDir, enabledPluginList(cfg))
	smimeDir := filepath.Join(*staticRoot, "snappymail", "v", ass.Version, "app", "libraries", "snappymail", "smime")
	if err := smimex.SetCA(filepath.Join(smimeDir, "snappymail.crt"), filepath.Join(smimeDir, "snappymail.key")); err != nil {
		log.Printf("smime CA not loaded (CreateCertificate disabled): %v", err)
	}
	log.Printf("loaded: title=%q theme=%s domains=%d salt=%v version=%s",
		cfg.Title, cfg.Theme, len(doms.List()), cfg.Salt != "", ass.Version)

	srv := api.New(cfg, doms, ass)
	srv.HostOverride = *hostOverride
	log.Printf("smgo listening on http://%s", *listen)
	log.Fatal(http.ListenAndServe(*listen, srv))
}

// enabledPluginList returns config plugins/enabled_list (empty when plugins off).
func enabledPluginList(cfg *config.App) []string {
	if !cfg.PluginsEnable {
		return nil
	}
	var res []string
	for _, x := range strings.Split(cfg.PluginsEnabledList, ",") {
		if x = strings.TrimSpace(x); x != "" {
			res = append(res, x)
		}
	}
	return res
}
