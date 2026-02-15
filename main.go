package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Subject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Letter string `json:"letter"`
	Color  string `json:"color"`
}

type StudySession struct {
	ID              string `json:"id"`
	SubjectID       string `json:"subject_id"`
	SubjectName     string `json:"subject_name,omitempty"`
	SubjectLetter   string `json:"subject_letter,omitempty"`
	SubjectColor    string `json:"subject_color,omitempty"`
	Date            string `json:"date"`
	IntervalMinutes int    `json:"interval_minutes"`
	CreatedAt       int64  `json:"created_at"`
}

type StoreData struct {
	Subjects []Subject      `json:"subjects"`
	Sessions []StudySession `json:"sessions"`
}

type AppStore struct {
	mu   sync.Mutex
	path string
	data StoreData
}

type StateResponse struct {
	Subjects      []Subject      `json:"subjects"`
	SessionTotal  int            `json:"session_total"`
	HoursTotal    float64        `json:"hours_total"`
	SubjectCounts []SubjectCount `json:"subject_counts"`
	Sessions      []SessionView  `json:"sessions"`
	DailyHours    []DayHours     `json:"daily_hours"`
	DailySessions []DaySessions  `json:"daily_sessions"`
}

type SubjectCount struct {
	SubjectID string `json:"subject_id"`
	Name      string `json:"name"`
	Letter    string `json:"letter"`
	Color     string `json:"color"`
	Count     int    `json:"count"`
}

type SessionView struct {
	ID              string `json:"id"`
	SubjectID       string `json:"subject_id"`
	Name            string `json:"name"`
	Letter          string `json:"letter"`
	Color           string `json:"color"`
	IntervalMinutes int    `json:"interval_minutes"`
	CreatedAt       int64  `json:"created_at"`
}

type DayHours struct {
	Date  string  `json:"date"`
	Hours float64 `json:"hours"`
}

type DaySessions struct {
	Date  string `json:"date"`
	Total int    `json:"total"`
}

func main() {
	dataFile := envOrDefault("DATA_FILE", "data.json")
	store, err := NewAppStore(dataFile)
	if err != nil {
		log.Fatalf("failed to initialize store: %v", err)
	}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(indexHTML))
	})

	http.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		date := r.URL.Query().Get("date")
		if date == "" {
			date = time.Now().Format("2006-01-02")
		}
		if !validDate(date) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "date must be YYYY-MM-DD"})
			return
		}

		state := store.StateForDate(date)
		writeJSON(w, http.StatusOK, state)
	})

	http.HandleFunc("/api/subjects", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var req struct {
				Name   string `json:"name"`
				Letter string `json:"letter"`
				Color  string `json:"color"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
				return
			}

			subject, err := store.AddSubject(req.Name, req.Letter, req.Color)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusCreated, subject)
		case http.MethodPatch:
			var req struct {
				ID    string `json:"id"`
				Color string `json:"color"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
				return
			}

			subject, err := store.UpdateSubjectColor(req.ID, req.Color)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, subject)
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if id == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
				return
			}
			if err := store.RemoveSubject(id); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			methodNotAllowed(w)
			return
		}
	})

	http.HandleFunc("/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var req struct {
				SubjectID string `json:"subject_id"`
				Date      string `json:"date"`
				Interval  int    `json:"interval_minutes"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
				return
			}

			session, err := store.AddSession(req.SubjectID, req.Date, req.Interval)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}

			writeJSON(w, http.StatusCreated, session)
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if id == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
				return
			}
			if err := store.RemoveSession(id); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			methodNotAllowed(w)
			return
		}
	})

	addr := resolveListenAddr()
	log.Printf("Study tracker running on %s (data file: %s)", addr, dataFile)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatal(err)
	}
}

func NewAppStore(path string) (*AppStore, error) {
	dir := filepath.Dir(path)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("failed to create data directory: %w", err)
		}
	}

	store := &AppStore{path: path}
	if err := store.load(); err != nil {
		return nil, err
	}
	if len(store.data.Subjects) == 0 {
		store.data.Subjects = []Subject{
			{ID: newID(), Name: "Math", Letter: "M", Color: "#2a9d8f"},
			{ID: newID(), Name: "Physics", Letter: "P", Color: "#e76f51"},
			{ID: newID(), Name: "History", Letter: "H", Color: "#457b9d"},
		}
		if err := store.save(); err != nil {
			return nil, err
		}
	}
	return store, nil
}

func (s *AppStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.data = StoreData{}
		return nil
	}
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		s.data = StoreData{}
		return nil
	}

	var data StoreData
	if err := json.Unmarshal(b, &data); err != nil {
		return fmt.Errorf("invalid data file format: %w", err)
	}
	changed := false
	for i := range data.Sessions {
		if strings.TrimSpace(data.Sessions[i].ID) == "" {
			data.Sessions[i].ID = newID()
			changed = true
		}
		if strings.TrimSpace(data.Sessions[i].SubjectName) == "" {
			for _, subject := range data.Subjects {
				if subject.ID == data.Sessions[i].SubjectID {
					data.Sessions[i].SubjectName = subject.Name
					data.Sessions[i].SubjectLetter = subject.Letter
					data.Sessions[i].SubjectColor = subject.Color
					changed = true
					break
				}
			}
		}
	}
	s.data = data
	if changed {
		return s.save()
	}
	return nil
}

func (s *AppStore) save() error {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, b, 0644)
}

func (s *AppStore) AddSubject(name, letter, color string) (Subject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name = strings.TrimSpace(name)
	letter = strings.ToUpper(strings.TrimSpace(letter))
	color = strings.TrimSpace(color)

	if name == "" {
		return Subject{}, errors.New("name is required")
	}
	if letter == "" {
		return Subject{}, errors.New("letter is required")
	}
	runes := []rune(letter)
	if len(runes) != 1 {
		return Subject{}, errors.New("letter must be a single character")
	}
	if color == "" {
		color = "#264653"
	}

	subject := Subject{ID: newID(), Name: name, Letter: letter, Color: color}
	s.data.Subjects = append(s.data.Subjects, subject)
	if err := s.save(); err != nil {
		return Subject{}, err
	}
	return subject, nil
}

func (s *AppStore) AddSession(subjectID, date string, intervalMinutes int) (StudySession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	subjectID = strings.TrimSpace(subjectID)
	date = strings.TrimSpace(date)

	if subjectID == "" {
		return StudySession{}, errors.New("subject_id is required")
	}
	if !validDate(date) {
		return StudySession{}, errors.New("date must be YYYY-MM-DD")
	}
	if intervalMinutes <= 0 {
		return StudySession{}, errors.New("interval_minutes must be a positive integer")
	}
	if intervalMinutes > 720 {
		return StudySession{}, errors.New("interval_minutes must be 720 or less")
	}

	found := false
	var sessionSubject Subject
	for _, subject := range s.data.Subjects {
		if subject.ID == subjectID {
			found = true
			sessionSubject = subject
			break
		}
	}
	if !found {
		return StudySession{}, errors.New("subject does not exist")
	}

	session := StudySession{
		ID:              newID(),
		SubjectID:       subjectID,
		SubjectName:     sessionSubject.Name,
		SubjectLetter:   sessionSubject.Letter,
		SubjectColor:    sessionSubject.Color,
		Date:            date,
		IntervalMinutes: intervalMinutes,
		CreatedAt:       time.Now().Unix(),
	}
	s.data.Sessions = append(s.data.Sessions, session)
	if err := s.save(); err != nil {
		return StudySession{}, err
	}
	return session, nil
}

func (s *AppStore) RemoveSession(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("id is required")
	}

	found := false
	nextSessions := make([]StudySession, 0, len(s.data.Sessions))
	for _, session := range s.data.Sessions {
		if session.ID == sessionID {
			found = true
			continue
		}
		nextSessions = append(nextSessions, session)
	}
	if !found {
		return errors.New("session does not exist")
	}

	s.data.Sessions = nextSessions
	return s.save()
}

func (s *AppStore) RemoveSubject(subjectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	subjectID = strings.TrimSpace(subjectID)
	if subjectID == "" {
		return errors.New("id is required")
	}

	found := false
	nextSubjects := make([]Subject, 0, len(s.data.Subjects))
	for _, subject := range s.data.Subjects {
		if subject.ID == subjectID {
			found = true
			continue
		}
		nextSubjects = append(nextSubjects, subject)
	}
	if !found {
		return errors.New("subject does not exist")
	}
	s.data.Subjects = nextSubjects

	return s.save()
}

func (s *AppStore) UpdateSubjectColor(subjectID, color string) (Subject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	subjectID = strings.TrimSpace(subjectID)
	color = strings.TrimSpace(color)
	if subjectID == "" {
		return Subject{}, errors.New("id is required")
	}
	if color == "" {
		return Subject{}, errors.New("color is required")
	}
	if !validHexColor(color) {
		return Subject{}, errors.New("color must be a hex color like #264653")
	}

	for i := range s.data.Subjects {
		if s.data.Subjects[i].ID == subjectID {
			s.data.Subjects[i].Color = color
			if err := s.save(); err != nil {
				return Subject{}, err
			}
			return s.data.Subjects[i], nil
		}
	}

	return Subject{}, errors.New("subject does not exist")
}

func (s *AppStore) StateForDate(date string) StateResponse {
	s.mu.Lock()
	defer s.mu.Unlock()

	subjectMap := make(map[string]Subject, len(s.data.Subjects))
	for _, subject := range s.data.Subjects {
		subjectMap[subject.ID] = subject
	}

	counts := map[string]int{}
	hoursByDate := map[string]float64{}
	sessionsByDate := map[string]int{}
	sessionViews := make([]SessionView, 0)
	total := 0
	totalMinutes := 0
	for _, session := range s.data.Sessions {
		intervalMinutes := session.IntervalMinutes
		if intervalMinutes <= 0 {
			intervalMinutes = 60
		}
		hoursByDate[session.Date] += float64(intervalMinutes) / 60.0
		sessionsByDate[session.Date]++
		if session.Date != date {
			continue
		}
		total++
		totalMinutes += intervalMinutes
		counts[session.SubjectID]++
		subject, ok := subjectMap[session.SubjectID]
		if !ok {
			subject = Subject{
				ID:     session.SubjectID,
				Name:   session.SubjectName,
				Letter: session.SubjectLetter,
				Color:  session.SubjectColor,
			}
			if strings.TrimSpace(subject.Name) == "" {
				subject.Name = "Removed Subject"
			}
			if strings.TrimSpace(subject.Letter) == "" {
				subject.Letter = "?"
			}
			if strings.TrimSpace(subject.Color) == "" {
				subject.Color = "#9ca3af"
			}
		}
		sessionViews = append(sessionViews, SessionView{
			ID:              session.ID,
			SubjectID:       subject.ID,
			Name:            subject.Name,
			Letter:          subject.Letter,
			Color:           subject.Color,
			IntervalMinutes: intervalMinutes,
			CreatedAt:       session.CreatedAt,
		})
	}

	subjectCounts := make([]SubjectCount, 0, len(counts))
	for id, count := range counts {
		subject, ok := subjectMap[id]
		if !ok {
			for _, session := range s.data.Sessions {
				if session.SubjectID != id {
					continue
				}
				subject = Subject{
					ID:     id,
					Name:   session.SubjectName,
					Letter: session.SubjectLetter,
					Color:  session.SubjectColor,
				}
				break
			}
			if strings.TrimSpace(subject.Name) == "" {
				subject.Name = "Removed Subject"
			}
			if strings.TrimSpace(subject.Letter) == "" {
				subject.Letter = "?"
			}
			if strings.TrimSpace(subject.Color) == "" {
				subject.Color = "#9ca3af"
			}
		}
		subjectCounts = append(subjectCounts, SubjectCount{
			SubjectID: id,
			Name:      subject.Name,
			Letter:    subject.Letter,
			Color:     subject.Color,
			Count:     count,
		})
	}

	sort.Slice(subjectCounts, func(i, j int) bool {
		if subjectCounts[i].Count == subjectCounts[j].Count {
			return subjectCounts[i].Name < subjectCounts[j].Name
		}
		return subjectCounts[i].Count > subjectCounts[j].Count
	})

	sort.Slice(sessionViews, func(i, j int) bool {
		return sessionViews[i].CreatedAt > sessionViews[j].CreatedAt
	})

	dailyHours := make([]DayHours, 0, len(hoursByDate))
	for d, hours := range hoursByDate {
		dailyHours = append(dailyHours, DayHours{
			Date:  d,
			Hours: hours,
		})
	}
	sort.Slice(dailyHours, func(i, j int) bool {
		return dailyHours[i].Date > dailyHours[j].Date
	})

	dailySessions := make([]DaySessions, 0, len(sessionsByDate))
	for d, total := range sessionsByDate {
		dailySessions = append(dailySessions, DaySessions{
			Date:  d,
			Total: total,
		})
	}
	sort.Slice(dailySessions, func(i, j int) bool {
		return dailySessions[i].Date < dailySessions[j].Date
	})

	return StateResponse{
		Subjects:      append([]Subject(nil), s.data.Subjects...),
		SessionTotal:  total,
		HoursTotal:    float64(totalMinutes) / 60.0,
		SubjectCounts: subjectCounts,
		Sessions:      sessionViews,
		DailyHours:    dailyHours,
		DailySessions: dailySessions,
	}
}

func methodNotAllowed(w http.ResponseWriter) {
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func validDate(input string) bool {
	_, err := time.Parse("2006-01-02", input)
	return err == nil
}

func validHexColor(input string) bool {
	if len(input) != 7 || input[0] != '#' {
		return false
	}
	for _, ch := range input[1:] {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') && (ch < 'A' || ch > 'F') {
			return false
		}
	}
	return true
}

func newID() string {
	return fmt.Sprintf("s%x", time.Now().UnixNano())
}

func envOrDefault(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func resolveListenAddr() string {
	portValue := strings.TrimSpace(os.Getenv("PORT"))
	if portValue == "" {
		return ":8080"
	}
	if strings.HasPrefix(portValue, ":") {
		return portValue
	}
	if _, err := strconv.Atoi(portValue); err != nil {
		log.Printf("invalid PORT %q; falling back to :8080", portValue)
		return ":8080"
	}
	return ":" + portValue
}

const indexHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>Study Tracker</title>
  <style>
    :root {
      --bg-a: #f4f1de;
      --bg-b: #e5f4ff;
      --panel: #ffffff;
      --ink: #1f2937;
      --muted: #6b7280;
      --border: #d1d5db;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      font-family: "Trebuchet MS", "Segoe UI", sans-serif;
      color: var(--ink);
      background: radial-gradient(circle at top left, var(--bg-b), var(--bg-a));
      min-height: 100vh;
    }
    .container {
      max-width: 960px;
      margin: 24px auto;
      padding: 16px;
    }
    .card {
      background: var(--panel);
      border: 1px solid var(--border);
      border-radius: 14px;
      padding: 16px;
      margin-bottom: 16px;
      box-shadow: 0 8px 20px rgba(0,0,0,0.06);
    }
    h1 { margin: 0 0 8px; }
    .muted { color: var(--muted); margin: 0; }
    .row {
      display: flex;
      flex-wrap: wrap;
      gap: 10px;
      align-items: center;
      margin-top: 12px;
    }
    input, button {
      font: inherit;
      padding: 8px 10px;
      border: 1px solid var(--border);
      border-radius: 8px;
      background: white;
    }
    button {
      background: #111827;
      color: white;
      border-color: #111827;
      cursor: pointer;
    }
    button:hover { opacity: 0.92; }
    .circles {
      display: flex;
      flex-wrap: wrap;
      gap: 12px;
      margin-top: 14px;
    }
    .subject {
      width: 72px;
      height: 72px;
      border-radius: 999px;
      border: none;
      color: white;
      font-size: 26px;
      font-weight: 700;
      cursor: pointer;
      transition: transform 0.12s ease;
    }
    .subject:hover { transform: scale(1.06); }
    .subject-name {
      font-size: 12px;
      text-align: center;
      margin-top: 6px;
      max-width: 80px;
      word-break: break-word;
    }
    .subject-item { width: 80px; }
    .subject-remove {
      display: block;
      width: 22px;
      height: 22px;
      margin: 6px auto 0;
      padding: 0;
      font-size: 18px;
      line-height: 1;
      border-radius: 999px;
      background: #fff7f7;
      color: #b91c1c;
      border: 1px solid #fecaca;
      cursor: pointer;
    }
    .subject-remove:hover { background: #fee2e2; opacity: 1; }
    .session-item {
      display: flex;
      justify-content: space-between;
      align-items: center;
      gap: 10px;
    }
    .session-delete {
      width: 22px;
      height: 22px;
      padding: 0;
      flex-shrink: 0;
      border-radius: 999px;
      border: 1px solid #fecaca;
      background: #fff7f7;
      color: #b91c1c;
      font-size: 16px;
      line-height: 1;
      cursor: pointer;
    }
    .session-delete:hover { background: #fee2e2; opacity: 1; }
    .stats {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
      gap: 10px;
      margin-top: 12px;
    }
    .stat-box {
      border: 1px solid var(--border);
      border-radius: 10px;
      padding: 10px;
      background: #fafafa;
    }
    .chart-wrap {
      margin-top: 12px;
      border: 1px solid var(--border);
      border-radius: 10px;
      background: #fbfdff;
      padding: 10px;
      overflow-x: auto;
    }
    .chart-svg {
      display: block;
      width: 100%;
      min-width: 560px;
      height: 320px;
    }
    .chart-label {
      font-size: 12px;
      fill: var(--muted);
    }
    .chart-line {
      fill: none;
      stroke: #1d4ed8;
      stroke-width: 2.5;
      stroke-linecap: round;
      stroke-linejoin: round;
    }
    .chart-dot { fill: #1d4ed8; }
    .chart-grid {
      stroke: #e5e7eb;
      stroke-width: 1;
    }
    ul { margin: 10px 0 0; padding-left: 20px; }
    li { margin: 4px 0; }
  </style>
</head>
<body>
  <main class="container">
    <section class="card">
      <h1>Study Tracker</h1>
      <p class="muted">Click a circle to add one study session for the selected date.</p>
      <div class="row">
        <label for="studyDate"><strong>Date:</strong></label>
        <input id="studyDate" type="date" />
        <label for="intervalInput"><strong>Session interval (minutes):</strong></label>
        <input id="intervalInput" type="number" min="1" max="720" step="1" value="60" style="width: 120px;" />
      </div>
      <div id="circles" class="circles"></div>
    </section>

    <section class="card">
      <h2>Add Custom Subject Circle</h2>
      <div class="row">
        <input id="nameInput" placeholder="Subject name (e.g. Biology)" />
        <input id="letterInput" maxlength="1" placeholder="Letter" style="width: 90px; text-transform: uppercase;" />
        <input id="colorInput" type="color" value="#264653" />
        <button id="addSubjectBtn">Add Subject</button>
      </div>
    </section>

    <section class="card">
      <h2>Daily Summary</h2>
      <p id="totalText" class="muted"></p>
      <div id="stats" class="stats"></div>
      <h3>Session Log</h3>
      <ul id="sessionList"></ul>
      <h3>Hours by Day</h3>
      <ul id="dailyHoursList"></ul>
      <h3>Total Sessions by Date</h3>
      <div class="row">
        <label for="rangeDays"><strong>Date range (days):</strong></label>
        <input id="rangeDays" type="range" min="3" max="60" step="1" value="14" />
        <span id="rangeDaysValue" class="muted">14 days</span>
      </div>
      <div id="sessionGraph" class="chart-wrap"></div>
    </section>
  </main>

  <script>
    const state = {
      subjects: [],
      sessionTotal: 0,
      hoursTotal: 0,
      subjectCounts: [],
      sessions: [],
      dailyHours: [],
      dailySessions: []
    };

    const today = new Date().toISOString().slice(0, 10);
    const studyDate = document.getElementById('studyDate');
    const intervalInput = document.getElementById('intervalInput');
    const circles = document.getElementById('circles');
    const totalText = document.getElementById('totalText');
    const stats = document.getElementById('stats');
    const sessionList = document.getElementById('sessionList');
    const dailyHoursList = document.getElementById('dailyHoursList');
    const sessionGraph = document.getElementById('sessionGraph');
    const rangeDays = document.getElementById('rangeDays');
    const rangeDaysValue = document.getElementById('rangeDaysValue');

    studyDate.value = today;
    rangeDaysValue.textContent = rangeDays.value + ' days';

    function parseDate(input) {
      const parts = input.split('-').map(Number);
      return new Date(parts[0], parts[1] - 1, parts[2]);
    }

    function formatDate(date) {
      const y = date.getFullYear();
      const m = String(date.getMonth() + 1).padStart(2, '0');
      const d = String(date.getDate()).padStart(2, '0');
      return y + '-' + m + '-' + d;
    }

    function addDays(date, delta) {
      const next = new Date(date.getFullYear(), date.getMonth(), date.getDate());
      next.setDate(next.getDate() + delta);
      return next;
    }

    function buildDateRangeSeries() {
      const days = Math.max(3, Number.parseInt(rangeDays.value, 10) || 14);
      const endDate = parseDate(studyDate.value || today);
      const startDate = addDays(endDate, -(days - 1));
      const totalsByDate = new Map(state.dailySessions.map((d) => [d.date, d.total]));
      const series = [];
      for (let i = 0; i < days; i++) {
        const date = addDays(startDate, i);
        const key = formatDate(date);
        series.push({ date: key, total: totalsByDate.get(key) || 0 });
      }
      return series;
    }

    async function fetchState() {
      const date = studyDate.value || today;
      const res = await fetch('/api/state?date=' + encodeURIComponent(date));
      if (!res.ok) {
        alert('Failed to load state');
        return;
      }
      const data = await res.json();
      state.subjects = data.subjects;
      state.sessionTotal = data.session_total;
      state.hoursTotal = data.hours_total;
      state.subjectCounts = data.subject_counts;
      state.sessions = data.sessions;
      state.dailyHours = data.daily_hours || [];
      state.dailySessions = data.daily_sessions || [];
      render();
    }

    function render() {
      circles.innerHTML = '';
      state.subjects.forEach((subject) => {
        const wrapper = document.createElement('div');
        wrapper.className = 'subject-item';

        const btn = document.createElement('button');
        btn.className = 'subject';
        btn.style.background = subject.color;
        btn.textContent = subject.letter;
        btn.title = 'Add ' + subject.name + ' session';
        btn.onclick = () => addSession(subject.id);

        const label = document.createElement('div');
        label.className = 'subject-name';
        label.textContent = subject.name;

        const colorInput = document.createElement('input');
        colorInput.type = 'color';
        colorInput.value = subject.color;
        colorInput.style.display = 'none';
        colorInput.oninput = () => updateSubjectColor(subject.id, colorInput.value);

        const removeBtn = document.createElement('button');
        removeBtn.className = 'subject-remove';
        removeBtn.type = 'button';
        removeBtn.textContent = '-';
        removeBtn.title = 'Remove ' + subject.name;
        removeBtn.onclick = () => removeSubject(subject.id, subject.name);

        wrapper.appendChild(btn);
        wrapper.appendChild(label);
        wrapper.appendChild(colorInput);
        wrapper.appendChild(removeBtn);
        circles.appendChild(wrapper);
      });

      totalText.textContent = 'Total on ' + studyDate.value + ': ' + state.hoursTotal.toFixed(1) + ' hour(s) (' + state.sessionTotal + ' session(s))';

      stats.innerHTML = '';
      if (state.subjectCounts.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'muted';
        empty.textContent = 'No sessions yet for this date.';
        stats.appendChild(empty);
      } else {
        state.subjectCounts.forEach((item) => {
          const box = document.createElement('div');
          box.className = 'stat-box';
          box.innerHTML = '<strong>' + item.name + '</strong><br/>' + item.count + ' session(s)';
          box.style.borderLeft = '6px solid ' + item.color;
          stats.appendChild(box);
        });
      }

      sessionList.innerHTML = '';
      state.sessions.forEach((session) => {
        const li = document.createElement('li');
        li.className = 'session-item';
        const t = new Date(session.created_at * 1000);
        const hh = String(t.getHours()).padStart(2, '0');
        const mm = String(t.getMinutes()).padStart(2, '0');
        const text = document.createElement('span');
        text.textContent = hh + ':' + mm + ' - ' + session.name + ' (' + session.letter + ', ' + session.interval_minutes + ' min)';
        const deleteBtn = document.createElement('button');
        deleteBtn.className = 'session-delete';
        deleteBtn.type = 'button';
        deleteBtn.textContent = '-';
        deleteBtn.title = 'Delete session';
        deleteBtn.onclick = () => deleteSession(session.id);
        li.appendChild(text);
        li.appendChild(deleteBtn);
        sessionList.appendChild(li);
      });

      dailyHoursList.innerHTML = '';
      if (state.dailyHours.length === 0) {
        const li = document.createElement('li');
        li.className = 'muted';
        li.textContent = 'No recorded hours yet.';
        dailyHoursList.appendChild(li);
      } else {
        state.dailyHours.forEach((day) => {
          const li = document.createElement('li');
          li.textContent = day.date + ': ' + day.hours.toFixed(1) + ' hour(s)';
          dailyHoursList.appendChild(li);
        });
      }

      renderSessionGraph();
    }

    function renderSessionGraph() {
      sessionGraph.innerHTML = '';
      const series = buildDateRangeSeries();

      const width = Math.max(640, series.length * 64);
      const height = 360;
      const padTop = 20;
      const padRight = 20;
      const padBottom = 110;
      const padLeft = 48;
      const plotW = width - padLeft - padRight;
      const plotH = height - padTop - padBottom;
      const maxTotal = Math.max(...series.map((d) => d.total), 1);
      const desiredTickCount = 8;
      const yStep = maxTotal > desiredTickCount ? Math.ceil(maxTotal / desiredTickCount) : 1;
      const maxY = Math.ceil(maxTotal / yStep) * yStep;
      const yTickValues = [];
      for (let value = maxY; value >= 0; value -= yStep) {
        yTickValues.push(value);
      }
      const xStep = series.length > 1 ? plotW / (series.length - 1) : 0;

      const points = series.map((d, i) => {
        const x = series.length > 1 ? padLeft + i * xStep : padLeft + plotW / 2;
        const y = padTop + (1 - d.total / maxY) * plotH;
        return { x, y, date: d.date, total: d.total };
      });

      const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
      svg.setAttribute('class', 'chart-svg');
      svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
      svg.setAttribute('role', 'img');
      svg.setAttribute('aria-label', 'Line graph of total sessions by date');

      const yAxis = document.createElementNS('http://www.w3.org/2000/svg', 'line');
      yAxis.setAttribute('class', 'chart-grid');
      yAxis.setAttribute('x1', String(padLeft));
      yAxis.setAttribute('y1', String(padTop));
      yAxis.setAttribute('x2', String(padLeft));
      yAxis.setAttribute('y2', String(height - padBottom));
      svg.appendChild(yAxis);

      const xAxis = document.createElementNS('http://www.w3.org/2000/svg', 'line');
      xAxis.setAttribute('class', 'chart-grid');
      xAxis.setAttribute('x1', String(padLeft));
      xAxis.setAttribute('y1', String(height - padBottom));
      xAxis.setAttribute('x2', String(width - padRight));
      xAxis.setAttribute('y2', String(height - padBottom));
      svg.appendChild(xAxis);

      yTickValues.forEach((value) => {
        const y = padTop + (1 - value / maxY) * plotH;

        const grid = document.createElementNS('http://www.w3.org/2000/svg', 'line');
        grid.setAttribute('class', 'chart-grid');
        grid.setAttribute('x1', String(padLeft));
        grid.setAttribute('y1', String(y));
        grid.setAttribute('x2', String(width - padRight));
        grid.setAttribute('y2', String(y));
        svg.appendChild(grid);

        const label = document.createElementNS('http://www.w3.org/2000/svg', 'text');
        label.setAttribute('class', 'chart-label');
        label.setAttribute('x', String(padLeft - 8));
        label.setAttribute('y', String(y + 4));
        label.setAttribute('text-anchor', 'end');
        label.textContent = String(value);
        svg.appendChild(label);
      });

      const yTitle = document.createElementNS('http://www.w3.org/2000/svg', 'text');
      yTitle.setAttribute('class', 'chart-label');
      yTitle.setAttribute('x', '16');
      yTitle.setAttribute('y', String(padTop + plotH / 2));
      yTitle.setAttribute('text-anchor', 'middle');
      yTitle.setAttribute('transform', 'rotate(-90 16 ' + (padTop + plotH / 2).toFixed(1) + ')');
      yTitle.textContent = 'Total sessions';
      svg.appendChild(yTitle);

      const xTitle = document.createElementNS('http://www.w3.org/2000/svg', 'text');
      xTitle.setAttribute('class', 'chart-label');
      xTitle.setAttribute('x', String(padLeft + plotW / 2));
      xTitle.setAttribute('y', String(height - 4));
      xTitle.setAttribute('text-anchor', 'middle');
      xTitle.textContent = 'Date';
      svg.appendChild(xTitle);

      const line = document.createElementNS('http://www.w3.org/2000/svg', 'polyline');
      line.setAttribute('class', 'chart-line');
      line.setAttribute('points', points.map((p) => p.x.toFixed(1) + ',' + p.y.toFixed(1)).join(' '));
      svg.appendChild(line);

      points.forEach((p) => {
        const dot = document.createElementNS('http://www.w3.org/2000/svg', 'circle');
        dot.setAttribute('class', 'chart-dot');
        dot.setAttribute('cx', p.x.toFixed(1));
        dot.setAttribute('cy', p.y.toFixed(1));
        dot.setAttribute('r', '3.5');
        dot.appendChild(document.createElementNS('http://www.w3.org/2000/svg', 'title')).textContent = p.date + ': ' + p.total + ' session(s)';
        svg.appendChild(dot);

        const dateLabel = document.createElementNS('http://www.w3.org/2000/svg', 'text');
        dateLabel.setAttribute('class', 'chart-label');
        dateLabel.setAttribute('x', p.x.toFixed(1));
        dateLabel.setAttribute('y', String(height - padBottom + 18));
        dateLabel.setAttribute('text-anchor', 'end');
        dateLabel.setAttribute('transform', 'rotate(-45 ' + p.x.toFixed(1) + ' ' + String(height - padBottom + 18) + ')');
        dateLabel.textContent = p.date;
        svg.appendChild(dateLabel);
      });

      sessionGraph.appendChild(svg);
    }

    async function addSession(subjectId) {
      const intervalMinutes = Number.parseInt(intervalInput.value, 10);
      if (!Number.isInteger(intervalMinutes) || intervalMinutes <= 0 || intervalMinutes > 720) {
        alert('Session interval must be a whole number between 1 and 720 minutes.');
        intervalInput.focus();
        return;
      }
      const res = await fetch('/api/sessions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ subject_id: subjectId, date: studyDate.value, interval_minutes: intervalMinutes })
      });
      if (!res.ok) {
        const err = await res.json().catch(() => ({ error: 'Failed to add session' }));
        alert(err.error || 'Failed to add session');
        return;
      }
      await fetchState();
    }

    async function addSubject() {
      const name = document.getElementById('nameInput').value.trim();
      const letter = document.getElementById('letterInput').value.trim().toUpperCase();
      const color = document.getElementById('colorInput').value;

      const res = await fetch('/api/subjects', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, letter, color })
      });
      if (!res.ok) {
        const err = await res.json().catch(() => ({ error: 'Failed to add subject' }));
        alert(err.error || 'Failed to add subject');
        return;
      }

      document.getElementById('nameInput').value = '';
      document.getElementById('letterInput').value = '';
      await fetchState();
    }

    async function deleteSession(sessionId) {
      const res = await fetch('/api/sessions?id=' + encodeURIComponent(sessionId), {
        method: 'DELETE'
      });
      if (!res.ok) {
        const err = await res.json().catch(() => ({ error: 'Failed to delete session' }));
        alert(err.error || 'Failed to delete session');
        return;
      }
      await fetchState();
    }

    async function removeSubject(subjectId, subjectName) {
      if (!confirm('Remove "' + subjectName + '" from circle options? Session history will be kept.')) {
        return;
      }
      const res = await fetch('/api/subjects?id=' + encodeURIComponent(subjectId), {
        method: 'DELETE'
      });
      if (!res.ok) {
        const err = await res.json().catch(() => ({ error: 'Failed to remove subject' }));
        alert(err.error || 'Failed to remove subject');
        return;
      }
      await fetchState();
    }

    async function updateSubjectColor(subjectId, color) {
      const res = await fetch('/api/subjects', {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id: subjectId, color })
      });
      if (!res.ok) {
        const err = await res.json().catch(() => ({ error: 'Failed to update subject color' }));
        alert(err.error || 'Failed to update subject color');
        return;
      }
      await fetchState();
    }

    document.getElementById('addSubjectBtn').addEventListener('click', addSubject);
    studyDate.addEventListener('change', fetchState);
    rangeDays.addEventListener('input', () => {
      rangeDaysValue.textContent = rangeDays.value + ' days';
      renderSessionGraph();
    });

    fetchState();
  </script>
</body>
</html>`
