# Locust load test for simple-service.
# Run:  locust -f loadtest/locustfile.py --host http://<service-host> \
#        --headless -u 200 -r 20 -t 5m --csv loadtest/result
#
# Two user classes:
#   * IngestUser  — POSTs telemetry JSON to /ingest (drives analytics)
#   * AnalyzeUser — GETs /analyze (reads cached snapshot)
import json
import random
import time

from locust import HttpUser, task, between, events


class IngestUser(HttpUser):
    weight = 8  # 80% of traffic
    wait_time = between(0.001, 0.005)

    def on_start(self):
        self.walk = 0.0

    @task
    def ingest(self):
        # Random-walk CPU with occasional spikes -> feeds the z-score detector
        self.walk = max(-8, min(8, self.walk + random.gauss(0, 0.3)))
        if random.random() < 0.002:  # ~0.2% spike events
            cpu = random.uniform(85, 99)
        else:
            cpu = max(1, min(99, 40 + random.gauss(0, 5) + self.walk))
        payload = {
            "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "cpu": round(cpu, 1),
            "rps": 1000,
        }
        with self.client.post("/ingest", data=json.dumps(payload),
                              headers={"Content-Type": "application/json"},
                              catch_response=True) as resp:
            if resp.status_code == 202:
                resp.success()
            else:
                resp.failure(f"status {resp.status_code}")


class AnalyzeUser(HttpUser):
    weight = 2  # 20% of traffic
    wait_time = between(0.05, 0.2)

    @task
    def analyze(self):
        with self.client.get("/analyze", catch_response=True) as resp:
            if resp.status_code == 200:
                resp.success()
            else:
                resp.failure(f"status {resp.status_code}")
