# LeafDetector API Specification

**Base URL:** `https://api.tradax.my`  
**Version:** v1  
**Auth:** API key as Bearer token — obtain from the TradaxAPI developer console.

---

## Overview

Submit a leaf image → get back disease classification, confidence score, and (if diseased) an agronomist remedy.

```
Client                      TradaxAPI                    Worker (GPU)
  │                             │                             │
  │  POST /api/v1/jobs          │                             │
  │ ─────────────────────────►  │                             │
  │  {job_id, status: queued}   │   enqueue to Redis          │
  │ ◄─────────────────────────  │ ──────────────────────────► │
  │                             │                             │ EfficientNetB3
  │  GET /api/v1/jobs/{job_id}  │                             │ + Ollama remedy
  │ ─────────────────────────►  │                             │
  │  {status: completed, ...}   │ ◄──────────────────────────  │
  │ ◄─────────────────────────  │                             │
```

Processing time: typically **2–8 seconds** (inference only) or **30–90 seconds** (with Ollama remedy).

---

## Authentication

All requests require an API key passed as a Bearer token:

```
Authorization: Bearer tdx_xxxxxxxxxxxxxxxxxxxxxxxx
```

---

## Endpoints

### 1. Submit a Job

```
POST /api/v1/jobs
Content-Type: multipart/form-data
Authorization: Bearer tdx_...
```

**Form fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `images` | file | Yes | Leaf photo. JPEG or PNG. Max 10 MB. **Exactly one image per job** — submitting multiple images returns 422. |
| `model` | string | No | Must be `leaf_disease`. Defaults to `document_ocr` if omitted. |
| `callback_url` | string | No | URL to POST result to when job completes. |

**Success response — HTTP 201:**

```json
{
  "job_id": "3f2e1a0b-4c5d-6e7f-8a9b-0c1d2e3f4a5b",
  "status": "queued",
  "credits_reserved": 1.0,
  "message": "Job queued successfully"
}
```

**Error responses:**

| HTTP | Reason |
|------|--------|
| 401 | Missing or invalid API key |
| 402 | Insufficient credits |
| 413 | Image exceeds 10 MB |
| 422 | Invalid model name, no image provided, or more than one image submitted |

---

### 2. Poll Job Status / Fetch Result

```
GET /api/v1/jobs/{job_id}
Authorization: Bearer tdx_...
```

**Response:**

```json
{
  "id": "3f2e1a0b-4c5d-6e7f-8a9b-0c1d2e3f4a5b",
  "status": "completed",
  "model": "leaf_disease",
  "doc_type": null,
  "credits_reserved": 1.0,
  "credits_charged": 1.0,
  "processing_ms": 4821,
  "result": "{\"disease\":\"Cercospora Leaf Spot\",\"confidence\":0.9312,\"remedy\":\"1. Immediate action...\"}",
  "error": null,
  "created_at": "2026-04-11T10:00:00",
  "completed_at": "2026-04-11T10:00:05"
}
```

> **Note:** `result` is a **JSON string** — parse it to get the structured data.

**Status values:**

| Status | Meaning |
|--------|---------|
| `queued` | Waiting in Redis queue |
| `processing` | Worker is running inference |
| `completed` | Done — read `result` field |
| `failed` | Unrecoverable error — read `error` field |

---

## Result Payload (after JSON.parse of `result`)

```json
{
  "disease": "Cercospora Leaf Spot",
  "confidence": 0.9312,
  "remedy": "1. Immediate action: Remove and dispose of affected leaves..."
}
```

| Field | Type | Description |
|-------|------|-------------|
| `disease` | string | One of the 6 classes below |
| `confidence` | float | 0.0–1.0 — model certainty |
| `remedy` | string \| null | Agronomist treatment plan. `null` if healthy or confidence ≤ 0.75 |

**Disease classes:**

| Class | Remedy generated? |
|-------|------------------|
| `Healthy Leaf` | Never |
| `Bacterial Spot` | Yes (if confidence > 0.75) |
| `Cercospora Leaf Spot` | Yes (if confidence > 0.75) |
| `Curl Virus` | Yes (if confidence > 0.75) |
| `Nutrition Deficiency` | Yes (if confidence > 0.75) |
| `White spot` | Yes (if confidence > 0.75) |

---

## Polling Strategy

Poll every **3 seconds**, up to **120 seconds** (40 attempts). Stop when `status` is `completed` or `failed`.

---

## Code Examples

---

### ESP32-CAM (Arduino / C++)

```cpp
#include <Arduino.h>
#include <WiFi.h>
#include <HTTPClient.h>
#include <ArduinoJson.h>
#include "esp_camera.h"

const char* WIFI_SSID     = "YOUR_SSID";
const char* WIFI_PASSWORD = "YOUR_PASSWORD";
const char* API_BASE      = "https://api.tradax.my";
const char* API_KEY       = "tdx_xxxxxxxxxxxxxxxxxxxxxxxx";

// ── Capture + submit ──────────────────────────────────────────────────────────
String submitLeafJob() {
  camera_fb_t* fb = esp_camera_fb_get();
  if (!fb) { Serial.println("Camera capture failed"); return ""; }

  HTTPClient http;
  http.begin(String(API_BASE) + "/api/v1/jobs");
  http.addHeader("Authorization", String("Bearer ") + API_KEY);

  // Build multipart body manually
  String boundary = "----TradaxBoundary";
  String body = "";
  body += "--" + boundary + "\r\n";
  body += "Content-Disposition: form-data; name=\"model\"\r\n\r\n";
  body += "leaf_disease\r\n";
  body += "--" + boundary + "\r\n";
  body += "Content-Disposition: form-data; name=\"images\"; filename=\"leaf.jpg\"\r\n";
  body += "Content-Type: image/jpeg\r\n\r\n";

  String tail = "\r\n--" + boundary + "--\r\n";

  uint8_t* buf = (uint8_t*)malloc(body.length() + fb->len + tail.length());
  size_t pos = 0;
  memcpy(buf + pos, body.c_str(), body.length()); pos += body.length();
  memcpy(buf + pos, fb->buf, fb->len);            pos += fb->len;
  memcpy(buf + pos, tail.c_str(), tail.length()); pos += tail.length();

  http.addHeader("Content-Type", "multipart/form-data; boundary=" + boundary);
  int code = http.POST(buf, pos);
  free(buf);
  esp_camera_fb_return(fb);

  if (code != 201) {
    Serial.printf("Submit failed: HTTP %d\n", code);
    http.end();
    return "";
  }

  StaticJsonDocument<256> doc;
  deserializeJson(doc, http.getString());
  http.end();
  return doc["job_id"].as<String>();
}

// ── Poll until completed ──────────────────────────────────────────────────────
void pollResult(const String& jobId) {
  HTTPClient http;
  for (int attempt = 0; attempt < 40; attempt++) {
    delay(3000);

    http.begin(String(API_BASE) + "/api/v1/jobs/" + jobId);
    http.addHeader("Authorization", String("Bearer ") + API_KEY);
    int code = http.GET();
    if (code != 200) { http.end(); continue; }

    StaticJsonDocument<2048> doc;
    deserializeJson(doc, http.getString());
    http.end();

    const char* status = doc["status"];
    if (strcmp(status, "completed") == 0) {
      StaticJsonDocument<1024> result;
      deserializeJson(result, doc["result"].as<String>());

      Serial.printf("Disease   : %s\n", result["disease"].as<const char*>());
      Serial.printf("Confidence: %.1f%%\n", result["confidence"].as<float>() * 100);
      if (!result["remedy"].isNull()) {
        Serial.printf("Remedy    : %s\n", result["remedy"].as<const char*>());
      }
      return;
    }
    if (strcmp(status, "failed") == 0) {
      Serial.println("Job failed: " + doc["error"].as<String>());
      return;
    }
    Serial.printf("Attempt %d — status: %s\n", attempt + 1, status);
  }
  Serial.println("Timeout — no result after 120s");
}

// ── Main loop — runs every 15 minutes ────────────────────────────────────────
void loop() {
  String jobId = submitLeafJob();
  if (jobId.length() > 0) pollResult(jobId);
  delay(15UL * 60 * 1000);
}
```

---

### Raspberry Pi (Python)

```python
import time
import json
import requests
from pathlib import Path

API_BASE = "https://api.tradax.my"
API_KEY  = "tdx_xxxxxxxxxxxxxxxxxxxxxxxx"
HEADERS  = {"Authorization": f"Bearer {API_KEY}"}


def submit_job(image_path: str) -> str:
    with open(image_path, "rb") as f:
        resp = requests.post(
            f"{API_BASE}/api/v1/jobs",
            headers=HEADERS,
            files={"images": (Path(image_path).name, f, "image/jpeg")},
            data={"model": "leaf_disease"},
            timeout=30,
        )
    resp.raise_for_status()
    return resp.json()["job_id"]


def poll_result(job_id: str, max_wait: int = 120) -> dict:
    deadline = time.time() + max_wait
    while time.time() < deadline:
        time.sleep(3)
        resp = requests.get(
            f"{API_BASE}/api/v1/jobs/{job_id}",
            headers=HEADERS,
            timeout=15,
        )
        resp.raise_for_status()
        data = resp.json()

        if data["status"] == "completed":
            return json.loads(data["result"])
        if data["status"] == "failed":
            raise RuntimeError(f"Job failed: {data['error']}")

        print(f"  status: {data['status']} ...")

    raise TimeoutError(f"No result after {max_wait}s")


def scan_leaf(image_path: str) -> None:
    print(f"Submitting {image_path} ...")
    job_id = submit_job(image_path)
    print(f"Job ID: {job_id}")

    result = poll_result(job_id)
    print(f"Disease   : {result['disease']}")
    print(f"Confidence: {result['confidence']:.1%}")
    if result["remedy"]:
        print(f"Remedy:\n{result['remedy']}")
    else:
        print("No remedy needed.")


if __name__ == "__main__":
    scan_leaf("/home/pi/captures/leaf.jpg")
```

**Install dependencies:**
```bash
pip install requests
```

**Capture from Pi Camera and scan every 15 minutes:**
```python
import subprocess, time

while True:
    subprocess.run(["libcamera-still", "-o", "/tmp/leaf.jpg", "--nopreview"], check=True)
    scan_leaf("/tmp/leaf.jpg")
    time.sleep(15 * 60)
```

---

### Flutter (Dart)

```dart
import 'dart:convert';
import 'dart:io';
import 'package:http/http.dart' as http;

const String _apiBase = 'https://api.tradax.my';
const String _apiKey  = 'tdx_xxxxxxxxxxxxxxxxxxxxxxxx';

Map<String, String> get _headers => {'Authorization': 'Bearer $_apiKey'};

// ── Submit ────────────────────────────────────────────────────────────────────
Future<String> submitLeafJob(File imageFile) async {
  final request = http.MultipartRequest(
    'POST',
    Uri.parse('$_apiBase/api/v1/jobs'),
  )
    ..headers.addAll(_headers)
    ..fields['model'] = 'leaf_disease'
    ..files.add(await http.MultipartFile.fromPath(
      'images',
      imageFile.path,
      filename: 'leaf.jpg',
    ));

  final streamed = await request.send().timeout(const Duration(seconds: 30));
  final response = await http.Response.fromStream(streamed);

  if (response.statusCode != 201) {
    throw Exception('Submit failed: ${response.statusCode} ${response.body}');
  }

  final body = jsonDecode(response.body) as Map<String, dynamic>;
  return body['job_id'] as String;
}

// ── Poll ──────────────────────────────────────────────────────────────────────
Future<Map<String, dynamic>> pollResult(
  String jobId, {
  Duration maxWait = const Duration(seconds: 120),
  Duration interval = const Duration(seconds: 3),
}) async {
  final deadline = DateTime.now().add(maxWait);

  while (DateTime.now().isBefore(deadline)) {
    await Future.delayed(interval);

    final response = await http.get(
      Uri.parse('$_apiBase/api/v1/jobs/$jobId'),
      headers: _headers,
    ).timeout(const Duration(seconds: 15));

    if (response.statusCode != 200) continue;

    final data = jsonDecode(response.body) as Map<String, dynamic>;
    final status = data['status'] as String;

    if (status == 'completed') {
      return jsonDecode(data['result'] as String) as Map<String, dynamic>;
    }
    if (status == 'failed') {
      throw Exception('Job failed: ${data['error']}');
    }
  }
  throw TimeoutException('No result after ${maxWait.inSeconds}s');
}

// ── Combined helper ───────────────────────────────────────────────────────────
Future<LeafResult> scanLeaf(File imageFile) async {
  final jobId = await submitLeafJob(imageFile);
  final result = await pollResult(jobId);
  return LeafResult.fromJson(result);
}

// ── Result model ──────────────────────────────────────────────────────────────
class LeafResult {
  final String disease;
  final double confidence;
  final String? remedy;

  const LeafResult({
    required this.disease,
    required this.confidence,
    this.remedy,
  });

  factory LeafResult.fromJson(Map<String, dynamic> json) => LeafResult(
        disease:    json['disease']    as String,
        confidence: (json['confidence'] as num).toDouble(),
        remedy:     json['remedy']     as String?,
      );

  bool get isHealthy => disease == 'Healthy Leaf';
  String get confidencePercent => '${(confidence * 100).toStringAsFixed(1)}%';
}

// ── Usage in a widget ─────────────────────────────────────────────────────────
//
// final result = await scanLeaf(imageFile);
// print(result.disease);          // "Cercospora Leaf Spot"
// print(result.confidencePercent); // "93.1%"
// print(result.remedy);           // "1. Immediate action: ..."
```

**pubspec.yaml dependency:**
```yaml
dependencies:
  http: ^1.2.0
```

---

## Callback URL (optional — server-push alternative to polling)

If you pass `callback_url` when submitting, TradaxAPI will POST the result to your URL when the job completes. Useful for Raspberry Pi servers that can open an inbound port.

**Callback payload (POST to your URL):**
```json
{
  "job_id": "3f2e1a0b-...",
  "status": "completed",
  "result": {
    "disease": "Cercospora Leaf Spot",
    "confidence": 0.9312,
    "remedy": "1. Immediate action..."
  },
  "error": null
}
```

> Note: `result` in the callback is already a parsed object, not a JSON string.

---

## Image Guidelines

| Requirement | Value |
|-------------|-------|
| Format | JPEG or PNG |
| Max size | 10 MB |
| Recommended resolution | 640×480 or higher |
| Framing | Single leaf, filling most of the frame |
| Lighting | Natural daylight preferred; avoid harsh shadows |
| Focus | Leaf surface must be sharp |

---

## Rate Limits & Credits

- Each job costs **1 credit**
- Credits are reserved on submission and charged on completion
- Insufficient credits → `402 Payment Required` from the credit service
