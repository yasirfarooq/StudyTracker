# Study Tracker (Go, Local Storage)

A web app to track study sessions by subject and date.

## Features
- Clickable subject circles with custom letters (e.g. `M` for Math).
- Clicking a circle adds one study session for the selected date.
- Set a custom session interval (in minutes) before adding each session.
- Add custom subject circles (name, letter, color).
- Daily totals:
  - total sessions per day
  - sessions per subject for that day
- Local persistence in a JSON file (no database required).

## Run locally
1. Ensure Go 1.22+ is installed.
2. From this folder:
   ```bash
   go run main.go
   ```
3. Open:
   - `http://localhost:8080`

## Configuration
- `PORT`: HTTP port (default: `8080`).
- `DATA_FILE`: path to JSON data file (default: `data.json`).

Examples:
```bash
PORT=9090 DATA_FILE=./storage/data.json go run main.go
```

## Deploy on Render
1. Push this repo to GitHub.
2. In Render, create a new **Web Service** from the repo.
3. Set:
   - Build Command: `go build -o studytracker main.go`
   - Start Command: `./studytracker`
4. Add environment variable:
   - `DATA_FILE=/var/data/data.json`
5. Add a **Persistent Disk** in Render:
   - Mount path: `/var/data`
6. Deploy.

Render automatically sets `PORT`, and the app now reads it.

## Data file notes
- If `DATA_FILE` is not set, data is stored in `data.json` in the working directory.
- Deleting the data file resets subjects/sessions.
