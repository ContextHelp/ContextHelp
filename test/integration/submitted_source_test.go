package integration

// A submission is processed from the bytes it carries. Its source is a
// label: the server never opens it, and a payload that names a server
// directory or file is not read unless the server queued that job itself.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/ideacrafterslabs/ctxt/internal/contentenc"
	grpcserver "github.com/ideacrafterslabs/ctxt/internal/server/grpc"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// canary is text only the server's own file holds.
const canary = "canaryheldonlyontheserver"

func docxBytes(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	require.NoError(t, err)
	_, err = w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` +
		text + `</w:t></w:r></w:p></w:body></w:document>`))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// pdfBytes is a one-page PDF showing text; pdftotext rebuilds the missing
// cross-reference table.
func pdfBytes(text string) []byte {
	stream := "BT /F1 12 Tf 20 100 Td (" + text + ") Tj ET"
	return []byte("%PDF-1.4\n" +
		"1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n" +
		"2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n" +
		"3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 600 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >> endobj\n" +
		"4 0 obj << /Length " + itoa(len(stream)) + " >> stream\n" + stream + "\nendstream endobj\n" +
		"5 0 obj << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> endobj\n" +
		"trailer << /Root 1 0 R >>\n%%EOF\n")
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func serverFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// settled waits for jobID to complete or fail.
func settled(t *testing.T, env *testEnv, jobID string) *storage.Job {
	t.Helper()
	var job *storage.Job
	require.Eventually(t, func() bool {
		j, err := env.svc.GetJob(ownerCtx(), jobID)
		if err != nil {
			return false
		}
		job = j
		return j.Status == storage.JobCompleted || j.Status == storage.JobFailed
	}, 30*time.Second, 20*time.Millisecond)
	return job
}

// assertNoCanary fails when anything stored or reported holds the server
// file's text.
func assertNoCanary(t *testing.T, env *testEnv, job *storage.Job) {
	t.Helper()
	// Fan-out items are jobs of their own: give them time to land.
	require.Never(t, func() bool {
		objs, _, err := env.driver.Objects().List(ownerCtx(), storage.ObjectFilter{Limit: 100})
		require.NoError(t, err)
		for _, o := range objs {
			b, err := json.Marshal(o)
			require.NoError(t, err)
			if bytes.Contains(bytes.ToLower(b), []byte(canary)) {
				return true
			}
		}
		return false
	}, 500*time.Millisecond, 50*time.Millisecond, "the server file's text was stored")
	assert.NotContains(t, job.Error, canary)
}

func viaHTTP(t *testing.T, env *testEnv, pipeline, source, content string) string {
	t.Helper()
	wire, enc := contentenc.Encode(content)
	body, err := json.Marshal(map[string]string{
		"content": wire, "content_encoding": enc, "pipeline": pipeline, "source": source, "type": "text",
	})
	require.NoError(t, err)
	return postForJobID(t, env.URL+"/api/v1/analyze", body)
}

func viaGRPC(t *testing.T, env *testEnv, pipeline, source, content string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	ctx, cancel := context.WithCancel(ownerCtx())
	t.Cleanup(cancel)
	srv := grpcserver.New(addr, env.svc)
	go func() { _ = srv.Start(ctx) }()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	callCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	res, err := pb.NewAnalyzeServiceClient(conn).Analyze(callCtx, &pb.AnalyzeRequest{
		Content: content, Pipeline: pipeline, Source: source, Type: "text",
	}, grpc.WaitForReady(true))
	require.NoError(t, err)
	return res.JobId
}

func resultText(t *testing.T, env *testEnv, job *storage.Job) string {
	t.Helper()
	require.Equal(t, storage.JobCompleted, job.Status, job.Error)
	obj, err := env.driver.Objects().Get(ownerCtx(), job.ResultID)
	require.NoError(t, err)
	b, err := json.Marshal(obj.Sections)
	require.NoError(t, err)
	return string(b)
}

func TestSubmittedDocumentIsReadFromItsBytes(t *testing.T) {
	// HTTP: the transport that carries binary content.
	for name, submit := range map[string]func(*testing.T, *testEnv, string, string, string) string{"http": viaHTTP} {
		t.Run(name+"/office", func(t *testing.T) {
			env := startTestEnv(t)
			defer env.stop(t)
			source := serverFile(t, "private.docx", docxBytes(t, canary))
			job := settled(t, env, submit(t, env, "doc.office", source, string(docxBytes(t, "submittedwords"))))
			assert.Contains(t, resultText(t, env, job), "submittedwords")
			assertNoCanary(t, env, job)
		})
		t.Run(name+"/pdf", func(t *testing.T) {
			if _, err := exec.LookPath("pdftotext"); err != nil {
				t.Skip("pdftotext not installed")
			}
			env := startTestEnv(t)
			defer env.stop(t)
			source := serverFile(t, "private.pdf", pdfBytes(canary))
			job := settled(t, env, submit(t, env, "doc.pdf", source, string(pdfBytes("submittedwords"))))
			assert.Contains(t, resultText(t, env, job), "submittedwords")
			assertNoCanary(t, env, job)
		})
	}
}

// gRPC carries content as a string, so binary documents do not travel
// intact; whatever does arrive, the source is not opened.
func TestGRPCSubmissionNeverOpensItsSource(t *testing.T) {
	for _, tc := range []struct {
		pipeline, name string
		data           []byte
	}{
		{"doc.pdf", "private.pdf", pdfBytes(canary)},
		{"doc.office", "private.docx", docxBytes(t, canary)},
	} {
		t.Run(tc.pipeline, func(t *testing.T) {
			if _, err := exec.LookPath("pdftotext"); err != nil && tc.pipeline == "doc.pdf" {
				t.Skip("pdftotext not installed")
			}
			env := startTestEnv(t)
			defer env.stop(t)
			source := serverFile(t, tc.name, tc.data)
			job := settled(t, env, viaGRPC(t, env, tc.pipeline, source, "plain words"))
			assertNoCanary(t, env, job)
		})
	}
}

// Content that decodes to nothing is not a request to read the source,
// whatever the source claims to be.
func TestEmptyContentNeverReadsTheSource(t *testing.T) {
	path := serverFile(t, "private.md", []byte(canary))
	for _, source := range []string{path, "watch:generic:" + path, "watcher/screen", "file"} {
		t.Run(source, func(t *testing.T) {
			env := startTestEnv(t)
			defer env.stop(t)
			id, err := env.svc.Analyze(ownerCtx(), service.AnalyzeRequest{
				Content: "\n", ContentEncoding: "base64", Pipeline: "doc.markdown", Source: source, Type: "text",
			})
			require.NoError(t, err)
			job := settled(t, env, id)
			assert.Equal(t, storage.JobFailed, job.Status)
			assertNoCanary(t, env, job)
		})
	}
}

func slackExport(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "general"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "channels.json"), []byte(`[{"id":"C1","name":"general"}]`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "users.json"), []byte(`[{"id":"U1","name":"ann"}]`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "general", "2026-01-02.json"),
		[]byte(`[{"type":"message","user":"U1","text":"`+canary+`","ts":"1767355200.000100"}]`), 0o600))
	return dir
}

func discordExport(t *testing.T) string {
	t.Helper()
	return serverFile(t, "export.json", []byte(`{"guild":{"id":"1","name":"g"},"channel":{"id":"2","name":"general"},`+
		`"messages":[{"id":"3","type":"Default","timestamp":"2026-01-02T00:00:00Z","content":"`+canary+`","author":{"id":"4","name":"ann"}}]}`))
}

// Only an importer run the server queued may name a server path: a
// submitted payload of the same shape is refused.
func TestSubmittedImportPayloadReadsNothing(t *testing.T) {
	for _, tc := range []struct{ pipeline, key, path string }{
		{"import.slack", "slack_export_dir", slackExport(t)},
		{"import.discord", "discord_export_file", discordExport(t)},
	} {
		t.Run(tc.pipeline, func(t *testing.T) {
			env := startTestEnv(t)
			defer env.stop(t)
			payload, err := json.Marshal(map[string]string{tc.key: tc.path})
			require.NoError(t, err)
			job := settled(t, env, viaHTTP(t, env, tc.pipeline, "importer:x", string(payload)))
			assert.Equal(t, storage.JobFailed, job.Status)
			assertNoCanary(t, env, job)

			// The refusal does not tell whether the path exists.
			missing, err := json.Marshal(map[string]string{tc.key: tc.path + ".absent"})
			require.NoError(t, err)
			other := settled(t, env, viaHTTP(t, env, tc.pipeline, "importer:x", string(missing)))
			assert.Equal(t, job.Error, other.Error)
		})
	}
}

// Jobs already in the queue carry whatever their caller sent: they are
// held to the same rule when they run.
func TestQueuedJobWithHostileSourceReadsNothing(t *testing.T) {
	docx := serverFile(t, "private.docx", docxBytes(t, canary))
	slackPayload, err := json.Marshal(map[string]string{"slack_export_dir": slackExport(t)})
	require.NoError(t, err)
	for name, job := range map[string]storage.Job{
		"office":    {Type: "ingest:text", Pipeline: "doc.office", Source: docx, Payload: "words"},
		"no-bytes":  {Type: "ingest:text", Pipeline: "doc.office", Source: docx},
		"importing": {Type: "ingest:text", Pipeline: "import.slack", Source: "x", Payload: string(slackPayload)},
	} {
		t.Run(name, func(t *testing.T) {
			env := startTestEnv(t)
			defer env.stop(t)
			now := time.Now().Truncate(time.Second)
			job.ID, job.Status, job.MaxRetries = uuid.NewString(), storage.JobPending, 1
			job.CreatedAt, job.UpdatedAt = now, now
			require.NoError(t, env.driver.Jobs().Create(ownerCtx(), &job))
			done := settled(t, env, job.ID)
			assert.Equal(t, storage.JobFailed, done.Status)
			assertNoCanary(t, env, done)
		})
	}
}

// The owner's importer runs keep reading the path the owner names.
func TestOwnerImporterRunStillReadsItsExport(t *testing.T) {
	for kind, req := range map[string]service.ImporterRunRequest{
		service.ImporterSlack:   {ExportDir: slackExport(t)},
		service.ImporterDiscord: {ExportFile: discordExport(t)},
	} {
		t.Run(kind, func(t *testing.T) {
			env := startTestEnv(t)
			defer env.stop(t)
			run, err := env.svc.RunImporter(ownerCtx(), kind, req)
			require.NoError(t, err)
			job := settled(t, env, run.RunID)
			require.Equal(t, storage.JobCompleted, job.Status, job.Error)
		})
	}
}

// The watcher and `ctxt analyze --file` send the file's bytes: they are
// processed, and a binary original is stored under the file's name.
func TestWatcherAndCLICapturesProcessTheirBytes(t *testing.T) {
	for name, tc := range map[string]struct{ source, pipeline, content, fileName string }{
		"watcher": {"watch:generic:notes/report.docx", "doc.office", string(docxBytes(t, "watchedwords")), "report.docx"},
		"cli":     {"file", "", "watchedwords from a local file", ""},
	} {
		t.Run(name, func(t *testing.T) {
			env := startTestEnv(t)
			defer env.stop(t)
			id, err := env.svc.Analyze(ownerCtx(), service.AnalyzeRequest{
				Content: tc.content, Pipeline: tc.pipeline, Source: tc.source, Type: "text",
			})
			require.NoError(t, err)
			job := settled(t, env, id)
			require.Equal(t, storage.JobCompleted, job.Status, job.Error)
			obj, err := env.driver.Objects().Get(ownerCtx(), job.ResultID)
			require.NoError(t, err)
			b, err := json.Marshal(obj)
			require.NoError(t, err)
			if tc.fileName == "" {
				assert.Contains(t, string(b), "watchedwords")
				return
			}
			assert.Contains(t, obj.Sections[0].Content, "watchedwords")
			original, ok := blob.OriginalOf(obj)
			require.True(t, ok, "the original is kept")
			assert.Equal(t, tc.fileName, original.FileName)
		})
	}
}
