package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/db"
)

func send(t *testing.T, method, url, body string, header map[string]string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("the server must not grant other origins access")
	}
	return resp.StatusCode
}

func TestOtherWebsitesCannotChangeAnything(t *testing.T) {
	server, slug := setupTestAPI(t)
	api, page := server.URL+"/api/v1/projects/"+slug, server.URL+"/p/"+slug
	config := `{"default_type":"task","template_enforcement":"warn"}`

	if code := send(t, "POST", api+"/tasks", `{"title":"mine"}`, nil); code != http.StatusCreated {
		t.Fatalf("a client without an origin should work, got %d", code)
	}
	if code := send(t, "POST", page+"/settings/config", config, map[string]string{"Origin": server.URL, "Sec-Fetch-Site": "same-origin"}); code != http.StatusOK {
		t.Errorf("the UI itself should work, got %d", code)
	}

	evil := []map[string]string{
		{"Origin": "https://evil.example", "Content-Type": "text/plain"},
		{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"},
		{"Origin": "null"},
		{"Host": "rebind.evil.example", "Origin": "http://rebind.evil.example"},
	}
	for _, h := range evil {
		if code := send(t, "POST", page+"/settings/config", config, h); code != http.StatusForbidden {
			t.Errorf("config from %v: got %d", h, code)
		}
		if code := send(t, "POST", page+"/tasks/1/delete", "", h); code != http.StatusForbidden {
			t.Errorf("delete from %v: got %d", h, code)
		}
	}
	for _, action := range []string{"delete", "advance", "archive", "unarchive"} {
		if code := send(t, "GET", page+"/tasks/1/"+action, "", nil); code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: got %d", action, code)
		}
	}
	if code := send(t, "GET", api+"/tasks/1", "", nil); code != http.StatusOK {
		t.Errorf("the task should still be there, got %d", code)
	}
}

func TestNetworkServerAnswersToAnyName(t *testing.T) {
	manager, err := db.NewManagerWithRegistryDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	server := httptest.NewServer(NewRouter(core.NewProjectService(manager), Access{Network: true}))
	defer server.Close()

	lan := map[string]string{"Host": "tasks.lan:7842"}
	if code := send(t, "GET", server.URL+"/api/v1/health", "", lan); code != http.StatusOK {
		t.Errorf("health: %d", code)
	}
}

func TestAPIAgentEndpoints(t *testing.T) {
	server, slug := setupTestAPI(t)
	api := server.URL + "/api/v1/projects/" + slug
	for _, step := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/tasks", `{"title":"first"}`, 201},
		{"POST", "/tasks", `{"title":"second"}`, 201},
		{"POST", "/tasks/2/dependencies", `{"depends_on":[1]}`, 200},
		{"POST", "/tasks/1/dependencies", `{"depends_on":[2]}`, 400},
		{"POST", "/tasks/2/claim", `{"owner":"a"}`, 409},
		{"POST", "/tasks/1/claim", `{"owner":"a"}`, 200},
		{"POST", "/tasks/1/claim", `{"owner":"b"}`, 409},
		{"POST", "/tasks/1/notes", `{"author":"a","body":"hi"}`, 201},
		{"GET", "/tasks/1/notes", ``, 200},
		{"PATCH", "/tasks/1", `{"description":"x","expected_version":7}`, 409},
		{"DELETE", "/tasks/2/dependencies/1", ``, 200},
		{"DELETE", "/tasks/2/dependencies/1", ``, 404},
		{"GET", "/next", ``, 200},
		{"POST", "/tasks/1/complete", `{"note":`, 400},
		{"POST", "/tasks/1/complete", `{"note":"built it","author":"a"}`, 200},
		{"POST", "/tasks/2/complete", ``, 200},
	} {
		if code := send(t, step.method, api+step.path, step.body, nil); code != step.want {
			t.Errorf("%s %s %s: got %d, want %d", step.method, step.path, step.body, code, step.want)
		}
	}
}

func TestAllowedHosts(t *testing.T) {
	manager, err := db.NewManagerWithRegistryDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	projects := core.NewProjectService(manager)
	project, err := projects.Init(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		access Access
		host   string
		want   int
	}{
		{"local", Access{}, "localhost:7842", 200},
		{"local, foreign name", Access{}, "evil.example", 403},
		{"behind a proxy", Access{AllowedHosts: []string{"tasks.example.com"}}, "tasks.example.com", 200},
		{"behind a proxy, foreign name", Access{AllowedHosts: []string{"tasks.example.com"}}, "evil.example", 403},
		{"docker", Access{Network: true, AllowedHosts: []string{"localhost"}}, "localhost:7842", 200},
		{"docker, foreign name", Access{Network: true, AllowedHosts: []string{"localhost"}}, "evil.example:7842", 403},
	} {
		server := httptest.NewServer(NewRouter(projects, tc.access))
		h := map[string]string{"Host": tc.host}
		if code := send(t, "GET", server.URL+"/api/v1/projects", "", h); code != tc.want {
			t.Errorf("%s: read got %d", tc.name, code)
		}
		if code := send(t, "POST", server.URL+"/p/"+project.Slug+"/settings/config", `{"default_type":"task","template_enforcement":"warn"}`, h); code != tc.want {
			t.Errorf("%s: write got %d", tc.name, code)
		}
		server.Close()
	}
}

func TestUserClosesRoadmapItemInTheUI(t *testing.T) {
	server, slug := setupTestAPI(t)
	page, api := server.URL+"/p/"+slug, server.URL+"/api/v1/projects/"+slug
	for _, step := range []struct {
		method, url, body string
		want              int
	}{
		{"POST", page + "/roadmap", `{"title":"Launch"}`, 200},
		{"POST", page + "/roadmap", `{"title":" "}`, 400},
		{"GET", page + "/t/1", ``, 200},
		{"POST", api + "/tasks/1/complete", ``, 400},
		{"PATCH", api + "/tasks/1", `{"status":"done"}`, 400},
		{"POST", page + "/tasks/1/complete", ``, 200},
	} {
		if code := send(t, step.method, step.url, step.body, nil); code != step.want {
			t.Errorf("%s %s: got %d, want %d", step.method, step.url, code, step.want)
		}
	}
}
