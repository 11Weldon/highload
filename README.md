# simple-service — высоконагруженный Go-сервис с статистической аналитикой в Kubernetes

Учебный проект: сервис приёма потоковых метрик на Go (≥1000 RPS), аналитика
нагрузки на чистом Go (rolling average, окно 50; z-score детектор аномалий,
порог 2σ), кэширование в Redis, развертывание в Minikube с HPA, Ingress и
полным стеком мониторинга Prometheus + Grafana + Alertmanager.

## Структура проекта

```
├── main.go                     # входная точка: конфиг, HTTP-сервер, graceful shutdown
├── internal/
│   ├── analytics/analytics.go  # rolling window, z-score детектор (чистый Go)
│   ├── analytics/analytics_test.go # тесты точности на синтетике (>70%, FP<10%)
│   ├── cache/cache.go          # Redis-кэш с in-memory fallback
│   ├── metrics/metrics.go      # Prometheus-коллекторы
│   └── server/server.go        # HTTP-хендлеры + пайплайн goroutines/channels
├── cmd/loadgen/main.go         # генератор нагрузки фиксированного RPS
├── k8s/                        # манифесты: namespace, configmap, redis,
│                               # deployment, service, ingress, hpa,
│                               # servicemonitor, правила алертов, дашборды,
│                               # job нагрузочного теста
├── loadtest/                   # locustfile.py + скрипт Apache Bench
├── evidence/                   # текстовые доказательства (логи тестов)
├── screenshots/                # скриншоты для отчёта (см. docs/SCREENSHOTS_GUIDE.md)
├── docs/                       # отчёт, презентация, инструкция по скриншотам
├── Dockerfile                  # многостадийная сборка (~38 MB)
└── Dockerfile.loadgen          # образ генератора нагрузки
```

## Быстрый старт (локально, macOS)

Предусловия: Go 1.25+, Docker, Minikube, Helm 3+, kubectl.

```bash
# 1. Кластер и аддоны
minikube start --cpus=4 --memory=8g
minikube addons enable ingress metrics-server

# 2. Сборка и загрузка образов в Minikube
docker build -t go-service:latest .
docker build -t loadgen:latest -f Dockerfile.loadgen .
minikube image load go-service:latest loadgen:latest

# 3. Приложение (Redis, Go-сервис, HPA, Ingress, мониторинг приложений)
kubectl apply -f k8s/01-namespace.yaml
kubectl apply -f k8s/02-configmap.yaml -f k8s/03-redis.yaml \
  -f k8s/04-go-service.yaml -f k8s/05-hpa.yaml -f k8s/06-ingress.yaml \
  -f k8s/07-servicemonitor.yaml -f k8s/08-grafana-dashboards.yaml

# 4. Стек мониторинга (Prometheus + Grafana + Alertmanager)
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo update
helm upgrade --install monitoring prometheus-community/kube-prometheus-stack \
  -f k8s/monitoring-values.yaml -n monitoring --create-namespace

# 5. Проверка
kubectl get pods -n highload -w

# 6. Нагрузочный тест 1000 RPS на 5 минут (изнутри кластера)
kubectl apply -f k8s/09-loadtest-job.yaml
kubectl wait --for=condition=complete job/loadtest-1000rps -n highload --timeout=420s
kubectl logs -n highload job/loadtest-1000rps
```

Доступ к UI:

```bash
kubectl -n monitoring port-forward svc/monitoring-grafana 13000:80
# Grafana: http://localhost:13000  (admin/admin), дашборды "Highload — *"

kubectl -n monitoring port-forward svc/monitoring-kube-prometheus-prometheus 9090:9090
# Prometheus: http://localhost:9090 (Targets, Alerts)

kubectl -n monitoring port-forward svc/monitoring-kube-prometheus-alertmanager 9093:9093
# Alertmanager: http://localhost:9093
```

## Альтернатива: Redis через Helm (bitnami)

Манифест `k8s/03-redis.yaml` уже разворачивает standalone Redis с
eviction-политикой `allkeys-lru`. Эквивалент через Helm-чарт:

```bash
helm install redis bitnami/redis -n highload \
  --set architecture=standalone --set auth.enabled=false
# имя сервиса совпадает: redis-master.highload.svc.cluster.local:6379
```

## Онлайн-лаборатория вместо локальной машины (Killercoda)

1. Откройте https://killercoda.com/playgrounds/scenario/kubernetes — готовый кластер.
2. Установите Helm: `curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash`.
3. Сборка образов: в playground нет docker build в Minikube — соберите на
   Docker Hub через GitHub Actions или используйте `docker build` на ноде
   (в Killercoda docker доступен напрямую, `kind load docker-image`).
4. Все команды `kubectl`/`helm` идентичны шагам выше; `minikube image load`
   заменяется на `kind load docker-image go-service:latest`.
5. Локальные аналогии: `port-forward` работает так же; для доступа с ноутбука
   используйте `kubectl port-forward` вместо `minikube ip`.

## Тесты аналитики

```bash
go test ./internal/analytics/ -v        # точность прогноза, recall, FP-rate
go test -bench=. ./internal/analytics/  # производительность окна
```

## Ключевые результаты (см. evidence/)

| Тест | Результат |
|---|---|
| Unit-тесты: точность прогноза | 98.05% (>70% ✓) |
| Unit-тесты: recall детекции аномалий | 100% (>70% ✓) |
| Unit-тесты: false positive rate | 9.39% (<10% ✓) |
| Нагрузочный 1000 RPS × 5 мин (in-cluster) | 1000 RPS, 0 ошибок, p99 = 4.3 мс |
| Apache Bench (keep-alive, 1 под) | 22 195 RPS, 0 ошибок, p99 = 30 мс |
| HPA при 3000 RPS | 2 → 3 → 5 реплик, CPU 119% → 72% |
| Размер образа go-service | 37.6 MB (<300 MB ✓) |

## Отчёт и презентация

- `docs/SCREENSHOTS_GUIDE.md` — где и как сделать скриншоты для отчёта.
- `./build-report.sh` — собирает отчёт (DOCX + PDF) и презентацию (PDF),
  вставляя скриншоты из `screenshots/`, если они там есть.
