#!/usr/bin/env python3
"""Собирает отчёт и презентацию из шаблонов, вставляя скриншоты из screenshots/.

Usage: python3 tools/build_report.py   (обычно через ./build-report.sh)
"""
import os
import re
import shutil
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SHOTS = os.path.join(ROOT, "screenshots")
DOCS = os.path.join(ROOT, "docs")
REPORT = os.path.join(ROOT, "report")

# id -> (заголовок для подписи, команда-подсказка)
SHOTS_MANIFEST = {
    "01-pods": ("Поды приложения в namespace highload", "kubectl get pods -n highload -o wide"),
    "02-hpa": ("HPA: цель 70% CPU и события масштабирования", "kubectl describe hpa go-service-hpa -n highload | tail -8"),
    "03-grafana-rps": ("Grafana: дашборд RPS и трафика", "http://localhost:13000 → Highload — RPS"),
    "04-grafana-latency": ("Grafana: дашборд задержки (p50/p95/p99)", "http://localhost:13000 → Highload — Задержка"),
    "05-grafana-anomalies": ("Grafana: дашборд аномалий", "http://localhost:13000 → Highload — Аномалии"),
    "06-prometheus-targets": ("Prometheus: targets go-service UP", "http://localhost:9090/targets"),
    "07-prometheus-alerts": ("Prometheus: алерт HighAnomalyRate", "http://localhost:9090/alerts"),
    "08-alertmanager": ("Alertmanager: активный алерт", "http://localhost:9093"),
    "09-kubectl-top": ("Ресурсы подов и HPA под нагрузкой", "kubectl top pods -n highload && kubectl get hpa -n highload"),
    "10-service-logs": ("Логи сервиса: детекция аномалий", "kubectl logs -n highload deploy/go-service --tail=20 | grep anomaly"),
    "11-loadtest-result": ("Итог нагрузочного теста 1000 RPS", "kubectl logs -n highload job/loadtest-1000rps"),
    "11b-ab": ("Apache Bench: 22 195 RPS, 0 ошибок", "ab -k -n 50000 -c 50 http://…/ingest?cpu=45&rps=1000"),
    "12-minikube-dashboard": ("Minikube Dashboard: deployments", "minikube dashboard --url"),
    "13-ingress": ("Ingress и ответ через highload.local", "kubectl get ingress -n highload"),
    "14-redis": ("Redis: maxmemory и eviction policy", "kubectl exec -n highload deploy/redis -- redis-cli CONFIG GET maxmemory-policy"),
    "15-go-tests": ("Go-тесты аналитики: точность и FP-rate", "go test ./internal/analytics/ -v"),
}


def img_block(shot_id: str, extra_class: str = "") -> str:
    title, cmd = SHOTS_MANIFEST.get(shot_id, (shot_id, ""))
    png = os.path.join(SHOTS, f"{shot_id}.png")
    if os.path.exists(png):
        rel = f"assets/{shot_id}.png"
        return (f'<figure class="shot {extra_class}"><img src="{rel}" alt="{title}">'
                f'<figcaption>Скриншот. {title}</figcaption></figure>')
    return (f'<div class="shot placeholder {extra_class}">'
            f'<div class="ph-title">📷 Место для скриншота: {title}</div>'
            f'<div class="ph-cmd"><code>{cmd}</code></div>'
            f'<div class="ph-hint">см. docs/SCREENSHOTS_GUIDE.md, файл screenshots/{shot_id}.png</div>'
            f'</div>')


def build(template_name: str, out_name: str) -> None:
    with open(os.path.join(DOCS, template_name), encoding="utf-8") as f:
        html = f.read()
    html = re.sub(r"\{\{IMG:([a-z0-9-]+)\}\}", lambda m: img_block(m.group(1)), html)
    html = re.sub(r"\{\{IMG:([a-z0-9-]+)\|([a-z- ]+)\}\}",
                  lambda m: img_block(m.group(1), m.group(2)), html)
    out = os.path.join(REPORT, out_name)
    with open(out, "w", encoding="utf-8") as f:
        f.write(html)
    print(f"built {out}")


def main() -> None:
    os.makedirs(REPORT, exist_ok=True)
    assets = os.path.join(REPORT, "assets")
    os.makedirs(assets, exist_ok=True)
    if os.path.isdir(SHOTS):
        for f in os.listdir(SHOTS):
            if f.endswith(".png"):
                shutil.copy2(os.path.join(SHOTS, f), os.path.join(assets, f))
                print(f"copied {f}")
    build("report.template.html", "otchet.html")
    build("slides.template.html", "slides.html")


if __name__ == "__main__":
    sys.exit(main())
