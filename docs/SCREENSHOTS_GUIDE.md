# Инструкция по скриншотам для отчёта

Кластер и мониторинг уже запущены. Ты делаешь скриншоты по списку ниже,
**сохраняешь каждый в папку `screenshots/` с указанным именем файла** и
запускаешь `./build-report.sh` — отчёт и презентация пересоберутся уже с
ними. Если какого-то скриншота нет — в отчёте останется рамка-заглушка с
подсказкой, можно добавить позже.

Правила: скриншот делай **целиком окна терминала/браузера**, чтобы было видно
команду и результат. Формат PNG (Cmd+Shift+4 — область, Cmd+Shift+4+Space — окно).
Минимум нужно 10 штук (отмечены ★ — обязательные, остальные желательные).

Подготовь два окна терминала и держи открытыми port-forward'ы (выполни один раз):

```bash
kubectl -n monitoring port-forward svc/monitoring-grafana 13000:80 &
kubectl -n monitoring port-forward svc/monitoring-kube-prometheus-prometheus 9090:9090 &
kubectl -n monitoring port-forward svc/monitoring-kube-prometheus-alertmanager 9093:9093 &
```

---

## ★ 1. Работающие поды — `01-pods.png`

```bash
kubectl get pods -n highload -o wide
```

На скриншоте: все поды `go-service-*` в STATUS **Running**, `redis-*` Running.
*Если реплик сейчас 2 — это нормально (HPA уже остыл после теста).*

## ★ 2. HPA и события масштабирования — `02-hpa.png`

```bash
kubectl get hpa -n highload
kubectl describe hpa go-service-hpa -n highload | tail -8
```

На скриншоте: TARGETS вида `NN%/70%`, MINPODS 2, MAXPODS 5. В Events — строки
`SuccessfulRescale ... New size: 3` и `New size: 5`.

## ★ 3. Дашборд Grafana «RPS и трафик» — `03-grafana-rps.png`

Браузер: **http://localhost:13000** → логин `admin`/`admin` → Dashboards →
**Highload — RPS и трафик**. Диапазон времени (справа вверху): **Last 1 hour**.

На скриншоте: графики не пустые (видна «ступенька» нагрузки тестов). Если пусто —
запусти нагрузку на пару минут в соседнем терминале и обнови страницу:

```bash
kubectl delete job loadtest-demo -n highload --ignore-not-found
sed 's/loadtest-1000rps/loadtest-demo/; s/"5m"/"3m"/' k8s/09-loadtest-job.yaml | kubectl apply -f -
```

## ★ 4. Дашборд Grafana «Задержка» — `04-grafana-latency.png**

Там же: **Highload — Задержка (Latency)**. На скриншоте: p50/p95/p99, значения
в миллисекундах (единица `s` на оси, значения ~0.001–0.005).

## ★ 5. Дашборд Grafana «Аномалии» — `05-grafana-anomalies.png**

Там же: **Highload — Аномалии (z-score)**. На скриншоте: график
«Аномалий в минуту» с красной линией порога 5, растущий кумулятивный график.

## ★ 6. Prometheus: targets — `06-prometheus-targets.png**

Браузер: **http://localhost:9090/targets** (фильтр по тексту `go-service`).

На скриншоте: обе записи job/go-service со статусом **UP**.

## ★ 7. Prometheus: алерт HighAnomalyRate — `07-prometheus-alerts.png**

Браузер: **http://localhost:9090/alerts**.

На скриншоте: правило `HighAnomalyRate` (группа highload.anomalies) в состоянии
**firing** (красная). Если оно inactive — запусти демо-нагрузку из п.3, подожди
1–2 минуты, обнови страницу.

## ★ 8. Alertmanager — `08-alertmanager.png**

Браузер: **http://localhost:9093**.

На скриншоте: алерт `HighAnomalyRate` в списке (может быть в Active или недавно
в Resolved — оба варианта подходят).

## ★ 9. Нагрузка в реальном времени — `09-kubectl-top.png**

Запусти демо-нагрузку (команда из п.3), затем в другом терминале:

```bash
kubectl top pods -n highload
kubectl get hpa -n highload
```

На скриншоте: поды go-service потребляют десятки–сотни mCPU, HPA показывает
возросший процент. Повтори команду 2–3 раза с интервалом ~20 сек и снимай, когда
REPLICAS выросла (3–5).

## ★ 10. Логи сервиса с аномалиями — `10-service-logs.png**

```bash
kubectl logs -n highload deploy/go-service --tail=20 | grep anomaly
```

На скриншоте: строки вида `anomaly: field=cpu z=2.25 cpu=59.4 rps=1000.0`.
Если пусто — сначала демо-нагрузка из п.3.

## ★ 11. Результат нагрузочного теста — `11-loadtest-result.png**

```bash
kubectl logs -n highload job/loadtest-1000rps
```

На скриншоте: сводка `loadgen summary`: achieved RPS 1000, failed 0,
p95/p99 в миллисекундах. (Если job удалён — запусти заново:
`kubectl delete job loadtest-1000rps -n highload --ignore-not-found && kubectl apply -f k8s/09-loadtest-job.yaml`,
подожди ~5.5 мин.) Можно также снять вывод Apache Bench:
`ab -k -n 50000 -c 50 "http://$(kubectl -n highload port-forward svc/go-service 18080:80 >/dev/null 2>&1 & echo localhost:18080)/ingest?cpu=45&rps=1000"`
и приложить вторым скриншотом `11b-ab.png`.

## 12. (желательно) Dashboard Minikube — `12-minikube-dashboard.png**

```bash
minikube dashboard --url
```

Открой выданный URL в браузере, зайди в namespace `highload` → Workloads →
Deployments. На скриншоте: go-service с живыми подами.

## 13. (желательно) Ingress — `13-ingress.png**

```bash
kubectl get ingress -n highload
echo "$(minikube ip) highload.local" | sudo tee -a /etc/hosts
curl http://highload.local/analyze
```

На скриншоте: ingress с ADDRESS и JSON-ответ сервиса.

## 14. (желательно) Redis eviction policy — `14-redis.png**

```bash
kubectl exec -n highload deploy/redis -- redis-cli CONFIG GET maxmemory-policy
kubectl exec -n highload deploy/redis -- redis-cli CONFIG GET maxmemory
```

На скриншоте: `allkeys-lru` и `268435456`.

## 15. (желательно) Тесты Go — `15-go-tests.png**

```bash
go test ./internal/analytics/ -v
```

На скриншоте: PASS и строки `forecast accuracy = 98%`, `detection recall = 100%`,
`false positive rate = 9%`.

---

## После скриншотов

```bash
./build-report.sh
```

Готовые файлы появятся в `report/`: `Отчет.docx`, `Отчет.pdf`, `Презентация.pdf`.
Проверь, что скриншоты вписались (в PDF они будут на местах рамок-заглушек).
