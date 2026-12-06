import { writeFileSync } from 'node:fs';

const datasource = { type: 'prometheus', uid: 'prometheus' };
const sumRate = (metric, labels = '') => `sum(rate(${metric}${labels ? `{${labels}}` : ''}[1m]))`;
const positiveRatio = (numerator, denominator) => `(${numerator} or (0 * ${denominator})) / (${denominator} > 0)`;
const latencyMs = (quantile, selector) => `1000 * histogram_quantile(${quantile}, sum by (le) (rate(stream_http_request_duration_seconds_bucket{${selector}}[1m])))`;
const anomalies = sumRate('stream_anomalies_total');
const predictions = sumRate('stream_predictions_total');
const cacheLookups = sumRate('stream_cache_requests_total', 'result=~"hit|miss"');
const deployment = 'namespace="stream",deployment="stream-api"';
const hpaCpu = 'namespace="stream",horizontalpodautoscaler="stream-api",metric_name="cpu",metric_target_type="utilization"';
const noDenominator = ' При нулевом знаменателе график оставляет пропуск.';

function panel(id, input) {
  const { title, description, series, expr, unit, decimals, max, stepped = false } = input;
  return {
    id,
    type: 'timeseries',
    title,
    description,
    datasource,
    gridPos: { x: ((id - 1) % 2) * 12, y: Math.floor((id - 1) / 2) * 10, w: 12, h: 10 },
    fieldConfig: { defaults: {
      color: { mode: 'fixed', fixedColor: 'blue' },
      unit,
      decimals,
      min: 0,
      ...(max === undefined ? {} : { max }),
      noValue: 'Нет данных',
      custom: {
        axisPlacement: 'left',
        axisColorMode: 'text',
        drawStyle: 'line',
        lineWidth: 2,
        lineInterpolation: stepped ? 'stepAfter' : 'linear',
        fillOpacity: 0,
        showPoints: 'auto',
        pointSize: 8,
        spanNulls: false,
        stacking: { mode: 'none' }
      }
    }, overrides: [] },
    options: {
      legend: { showLegend: true, displayMode: 'list', placement: 'bottom', calcs: [] },
      tooltip: { mode: 'single', sort: 'none' }
    },
    targets: [{ datasource, editorMode: 'code', expr, legendFormat: series, range: true, instant: false, refId: 'A' }]
  };
}

function dashboard(uid, title, description, tags, panels) {
  const model = {
    uid,
    title,
    description,
    tags: ['stream', ...tags],
    editable: true,
    schemaVersion: 39,
    version: 1,
    timezone: 'browser',
    graphTooltip: 1,
    time: { from: 'now-30m', to: 'now' },
    refresh: '10s',
    timepicker: { refresh_intervals: ['5s', '10s', '30s', '1m', '5m', '15m'] },
    panels: panels.map((item, index) => panel(index + 1, item))
  };
  writeFileSync(`${uid}.json`, `${JSON.stringify(model, null, 2)}\n`, 'utf8');
}

function httpPanels(method, route) {
  const endpoint = `${method} ${route}`;
  const selector = `route="${route}",method="${method}"`;
  const requests = sumRate('stream_http_requests_total', selector);
  const failures = sumRate('stream_http_requests_total', `${selector},code=~"5[0-9][0-9]"`);
  return [
    { title: `${endpoint} · Запросы в секунду (RPS)`, description: 'Скорость запросов по всем HTTP-кодам и репликам за последнюю минуту.', series: 'Запросы в секунду', expr: requests, unit: 'reqps', decimals: 2 },
    { title: `${endpoint} · Доступность`, description: 'Доля ответов без кода 5xx за последнюю минуту. Ответы 4xx не считаются сбоями сервера. Это оценка по трафику, а не внешняя проверка доступности.' + noDenominator, series: 'Ответы без 5xx', expr: `1 - (${positiveRatio(failures, requests)})`, unit: 'percentunit', decimals: 2, max: 1 },
    { title: `${endpoint} · Задержка p50`, description: 'Медиана длительности запросов по общей гистограмме всех реплик за последнюю минуту.', series: 'Медиана (p50)', expr: latencyMs(0.5, selector), unit: 'ms', decimals: 2 },
    { title: `${endpoint} · Задержка p95`, description: 'Оценка времени, за которое завершились 95% запросов. Квантиль вычисляется из общей гистограммы всех реплик за последнюю минуту.', series: '95-й процентиль (p95)', expr: latencyMs(0.95, selector), unit: 'ms', decimals: 2 }
  ];
}

dashboard('stream-api', 'Stream · HTTP API', 'Трафик, задержки и доля ответов без серверных ошибок для GET /analyze и POST /metrics. Скрейпы GET /metrics исключены. Окно расчёта — 1 минута.', ['api'], [
  ...httpPanels('GET', '/analyze'),
  ...httpPanels('POST', '/metrics')
]);

dashboard('stream-analytics', 'Stream · Аналитика и кэш', 'Аномалии, попадания в кэш и очередь обработки.', ['analytics'], [
  { title: 'Аномалии в минуту', description: 'Суммарная скорость обнаружения аномалий по всем репликам. Скорость за последнюю минуту пересчитана в аномалии в минуту.', series: 'Аномалии в минуту', expr: `60 * ${anomalies}`, unit: 'suffix: ан./мин', decimals: 1 },
  { title: 'Доля аномалий (anomaly_rate)', description: 'Число аномалий относительно числа предсказаний за последнюю минуту. Сначала скорости суммируются по всем репликам, затем вычисляется доля.' + noDenominator, series: 'Аномалии / предсказания', expr: positiveRatio(anomalies, predictions), unit: 'percentunit', decimals: 2, max: 1 },
  { title: 'Доля попаданий в кэш', description: 'Попадания / (попадания + промахи) за последнюю минуту. Обходы кэша (bypass) и ошибки (error) не входят в расчёт.' + noDenominator, series: 'Попадания / (попадания + промахи)', expr: positiveRatio(sumRate('stream_cache_requests_total', 'result="hit"'), cacheLookups), unit: 'percentunit', decimals: 2, max: 1 },
  { title: 'Глубина очереди', description: 'Мгновенное суммарное число заданий в локальных очередях всех реплик.', series: 'Задания в очереди', expr: 'sum(stream_processing_queue_depth)', unit: 'short', decimals: 0, stepped: true }
]);

dashboard('stream-kubernetes', 'Stream · Kubernetes и HPA', 'Реплики Deployment и автомасштабирование по CPU: stream/stream-api.', ['kubernetes', 'hpa'], [
  { title: 'Желаемые реплики', description: 'Число реплик, указанное в спецификации Deployment stream/stream-api. HPA обновляет это значение при масштабировании.', series: 'Желаемые реплики', expr: `max(kube_deployment_spec_replicas{${deployment}})`, unit: 'short', decimals: 0, stepped: true },
  { title: 'Доступные реплики', description: 'Число реплик Deployment stream/stream-api, которые Kubernetes считает доступными.', series: 'Доступные реплики', expr: `max(kube_deployment_status_replicas_available{${deployment}})`, unit: 'short', decimals: 0, stepped: true },
  { title: 'Текущая загрузка CPU по HPA', description: 'Текущее значение CPU из статуса HPA stream/stream-api, в процентах от запрошенного CPU (requests), а не от лимита. Может превышать 100%.', series: 'Текущая загрузка CPU', expr: `max(kube_horizontalpodautoscaler_status_target_metric{${hpaCpu}})`, unit: 'percent', decimals: 0, stepped: true },
  { title: 'Целевая загрузка CPU по HPA', description: 'Целевое среднее использование CPU в процентах от requests, заданное в спецификации HPA stream/stream-api.', series: 'Целевая загрузка CPU', expr: `max(kube_horizontalpodautoscaler_spec_target_metric{${hpaCpu}})`, unit: 'percent', decimals: 0, stepped: true }
]);
