package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	apiBase = "https://api.tradax.my"
	apiKey  = "tdx_ded14abb40d6da687226c014ea4279835199591f43b653e7bc777e8351d6c5e8"
)

type jobResponse struct {
	JobID string `json:"job_id"`
}

type pollResponse struct {
	Status string `json:"status"`
	Result string `json:"result"`
	Error  string `json:"error"`
}

type scanResult struct {
	Disease    string  `json:"disease"`
	Confidence float64 `json:"confidence"`
	Remedy     string  `json:"remedy"`
}

func submitJob(imagePath string) (string, error) {
	f, err := os.Open(imagePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("images", filepath.Base(imagePath))
	if err != nil {
		return "", err
	}
	if _, err = io.Copy(fw, f); err != nil {
		return "", err
	}
	_ = mw.WriteField("model", "leaf_disease")
	mw.Close()

	req, err := http.NewRequest(http.MethodPost, apiBase+"/api/v1/jobs", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("API error %d: %s", resp.StatusCode, string(body))
	}

	var jr jobResponse
	if err := json.Unmarshal(body, &jr); err != nil {
		return "", fmt.Errorf("parse error: %w (body: %s)", err, string(body))
	}
	return jr.JobID, nil
}

func pollResult(jobID string, onStatus func(string)) (*scanResult, error) {
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)

		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v1/jobs/%s", apiBase, jobID), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		var pr pollResponse
		if err := json.Unmarshal(body, &pr); err != nil {
			return nil, err
		}

		switch pr.Status {
		case "completed":
			var sr scanResult
			if err := json.Unmarshal([]byte(pr.Result), &sr); err != nil {
				return nil, err
			}
			return &sr, nil
		case "failed":
			return nil, fmt.Errorf("job failed: %s", pr.Error)
		default:
			onStatus(pr.Status)
		}
	}
	return nil, fmt.Errorf("timeout: no result after 120s")
}

var (
	reHeading  = regexp.MustCompile(`(?m)^#{1,6}\s*`)
	reBold     = regexp.MustCompile(`\*{1,2}([^*]+)\*{1,2}`)
	reListDash = regexp.MustCompile(`(?m)^\s*-\s+`)
)

func stripMarkdown(s string) string {
	s = reHeading.ReplaceAllString(s, "")
	s = reBold.ReplaceAllString(s, "$1")
	s = reListDash.ReplaceAllString(s, "• ")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	// Collapse 3+ blank lines into 2
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

func main() {
	a := app.New()
	w := a.NewWindow("LeafDetector")
	w.Resize(fyne.NewSize(960, 620))

	var selectedPath string

	// ── Left panel ──────────────────────────────────────────────
	imgPreview := canvas.NewImageFromFile("")
	imgPreview.FillMode = canvas.ImageFillContain
	imgPreview.SetMinSize(fyne.NewSize(300, 220))

	fileNameLabel := widget.NewLabel("No image selected")
	fileNameLabel.Alignment = fyne.TextAlignCenter

	diseaseVal := widget.NewLabelWithStyle("—", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	confBar := widget.NewProgressBar()
	confBar.Min, confBar.Max = 0, 1
	confPct := widget.NewLabelWithStyle("—", fyne.TextAlignCenter, fyne.TextStyle{})

	diagnosisBox := container.NewVBox(
		widget.NewSeparator(),
		widget.NewLabelWithStyle("Diagnosis", fyne.TextAlignCenter, fyne.TextStyle{Bold: true}),
		diseaseVal,
		confBar,
		container.NewCenter(confPct),
	)
	diagnosisBox.Hide()

	statusLabel := widget.NewLabel("")
	statusLabel.Alignment = fyne.TextAlignCenter
	progressBar := widget.NewProgressBarInfinite()
	progressBar.Hide()

	// ── Right panel ─────────────────────────────────────────────
	remedyVal := widget.NewLabel("")
	remedyVal.Wrapping = fyne.TextWrapWord

	remedyPanel := container.NewBorder(
		widget.NewLabelWithStyle("Remedy", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		nil, nil, nil,
		container.NewScroll(remedyVal),
	)
	remedyPanel.Hide()

	// ── Buttons ──────────────────────────────────────────────────
	var scanBtn *widget.Button

	selectBtn := widget.NewButtonWithIcon("Select Image", theme.FolderOpenIcon(), func() {
		fd := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
			if err != nil || reader == nil {
				return
			}
			reader.Close()
			selectedPath = reader.URI().Path()
			fileNameLabel.SetText(filepath.Base(selectedPath))
			imgPreview.File = selectedPath
			imgPreview.Refresh()
			scanBtn.Enable()
			diagnosisBox.Hide()
			remedyPanel.Hide()
			statusLabel.SetText("")
		}, w)
		fd.SetFilter(storage.NewExtensionFileFilter([]string{".jpg", ".jpeg", ".png"}))
		fd.Resize(fyne.NewSize(800, 560))
		fd.Show()
	})

	scanBtn = widget.NewButtonWithIcon("  Scan Leaf  ", theme.SearchIcon(), func() {
		scanBtn.Disable()
		selectBtn.Disable()
		diagnosisBox.Hide()
		remedyPanel.Hide()
		progressBar.Show()
		statusLabel.SetText("Submitting job...")

		go func() {
			defer func() {
				progressBar.Hide()
				scanBtn.Enable()
				selectBtn.Enable()
			}()

			jobID, err := submitJob(selectedPath)
			if err != nil {
				statusLabel.SetText("Error: " + err.Error())
				return
			}
			statusLabel.SetText(fmt.Sprintf("Job %s — analysing...", jobID))

			result, err := pollResult(jobID, func(s string) {
				statusLabel.SetText("Status: " + s + "...")
			})
			if err != nil {
				statusLabel.SetText("Error: " + err.Error())
				return
			}

			diseaseVal.SetText(result.Disease)
			confBar.SetValue(result.Confidence)
			confPct.SetText(fmt.Sprintf("%.1f%%", result.Confidence*100))
			if result.Remedy != "" {
				remedyVal.SetText(stripMarkdown(result.Remedy))
			} else {
				remedyVal.SetText("(none)")
			}
			diagnosisBox.Show()
			remedyPanel.Show()
			statusLabel.SetText("Scan complete.")
		}()
	})
	scanBtn.Disable()

	// ── Layout ───────────────────────────────────────────────────
	leftPanel := container.NewVBox(
		widget.NewCard("Image", "", container.NewVBox(
			imgPreview,
			fileNameLabel,
			container.NewCenter(selectBtn),
		)),
		container.NewCenter(scanBtn),
		progressBar,
		statusLabel,
		diagnosisBox,
	)

	split := container.NewHSplit(
		container.NewPadded(leftPanel),
		container.NewPadded(remedyPanel),
	)
	split.Offset = 0.42

	w.SetContent(split)
	w.ShowAndRun()
}
