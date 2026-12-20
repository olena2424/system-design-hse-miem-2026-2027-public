## 4. Результаты измерений

Все задержки — мс. Вход: 20 итераций/с, 90 с, count=4. Group включает ответы 201 и 409. Полный путь содержит повтор ключа. Номера коммитов, интервалы и image ID — в metadata.json каждого прогона.

| Версия | HTTP RPS | 5xx/сеть | Group p50 / p95 / p99 | Pay p50 / p95 / p99 | Успешные группы | I1–I7 | k6 exit |
|---|---:|---:|---|---|---:|---|---:|
| Baseline | 118.84 | 0.00% | 204.40 / 495.57 / 603.22 | 674.25 / 1090.85 / 1205.18 | 95.11% | 0 нарушений | 99 |
| Кэш геометрии | 122.03 | 0.00% | 41.58 / 258.83 / 375.50 | 401.60 / 777.79 / 974.42 | 98.44% | 0 нарушений | 99 |
| Пакетная вставка | 122.10 | 0.00% | 19.12 / 211.58 / 385.40 | 345.98 / 709.12 / 916.93 | 98.28% | 0 нарушений | 99 |
| Быстрый повтор (отклонён) | 122.94 | 0.00% | 28.48 / 281.85 / 397.60 | 390.32 / 784.31 / 1018.19 | 99.11% | 0 нарушений | 99 |
| Пакетные блокировки (финал) | 123.28 | 0.00% | 19.14 / 115.53 / 208.73 | 365.35 / 618.62 / 780.66 | 99.61% | 0 нарушений | 0 |

| Версия | Order p50 / p95 / p99 | Tickets p50 / p95 / p99 | Group p99 только 201 | Потерянные итерации |
|---|---|---|---:|---:|
| Baseline | 104.10 / 281.26 / 313.38 | 14.45 / 105.19 / 191.98 | 603.15 | 0 |
| Кэш геометрии | 22.47 / 165.46 / 220.04 | 4.80 / 78.06 / 94.83 | 377.35 | 0 |
| Пакетная вставка | 13.50 / 167.85 / 222.60 | 3.69 / 71.41 / 95.37 | 385.63 | 0 |
| Быстрый повтор (отклонён) | 18.41 / 177.28 / 218.68 | 4.54 / 80.16 / 103.34 | 397.62 | 0 |
| Пакетные блокировки (финал) | 15.86 / 106.09 / 199.06 | 3.99 / 64.40 / 85.39 | 206.72 | 0 |

Источники: [baseline](artifacts/friends-baseline/summary.json), [geometry](artifacts/friends-geometry/summary.json), [batch](artifacts/friends-batch/summary.json), [replay](artifacts/friends-replay/summary.json), [locks](artifacts/friends-locks/summary.json).

### SQL top-5 и CPU

| Версия | Top-5 по total_exec_time, с | Сумма top-5, с | CPU samples за 60 с |
|---|---|---:|---:|
| Baseline | catalog.bump_sector_version 13.70; catalog.seats_by_sector 12.31; booking.insert_hold 6.49; booking.insert_order_item 5.20; booking.lock_seat 4.31 | 42.00 | 26.06 с |
| Кэш геометрии | catalog.bump_sector_version 30.84; booking.insert_order_item 3.85; booking.insert_hold 3.74; catalog.projection_upsert 2.91; ticketing.insert 2.49 | 43.83 | 26.40 с |
| Пакетная вставка | catalog.bump_sector_version 38.87; booking.insert_order_item 2.62; catalog.projection_upsert 2.45; ticketing.insert 2.05; booking.insert_group_holds 1.87 | 47.85 | 25.12 с |
| Быстрый повтор (отклонён) | catalog.bump_sector_version 38.35; catalog.projection_upsert 3.03; booking.insert_order_item 2.94; ticketing.insert 2.41; booking.get_order 2.07 | 48.81 | 25.86 с |
| Пакетные блокировки (финал) | catalog.bump_sector_version 39.64; catalog.projection_upsert 3.09; booking.insert_order_item 2.59; ticketing.insert 2.32; booking.insert_group_holds 1.90 | 49.53 | 26.08 с |

Полные SQL: `pg-top.txt`; отдельные счётчики чтения геометрии и вставок: `pg-targets.txt`. Суммы SQL — накопленные времена, включая ожидания и асинхронную проекцию; их нельзя складывать с HTTP latency или считать CPU БД.

### Контроль обычного hold: стандартный storm

| Версия | HTTP RPS | HTTP-ошибки | p99 hold, мс | Инварианты | k6 exit |
|---|---:|---:|---:|---|---:|
| Baseline | 525.31 | 22.62% | 3020.38 | см. invariants.txt | 99 |
| Финал locks | 529.86 | 20.10% | 3010.60 | см. invariants.txt | 99 |

Ошибки в этой таблице — `http_req_failed` исходного storm, а не отдельный Rate 5xx. При ненулевых 5xx хвосты не интерпретируются как доказательство успеха. Источники: [baseline](artifacts/friends-storm-baseline/summary.json), [финал](artifacts/friends-storm-locks/summary.json).

### Итоговый повтор locks: все шаги

Поток и лимиты прежние: 20 итераций/с, 90 с, count=4. Дополнительно экспортированы гистограммы очереди и повтора ключа. Это отдельный повтор, а не замена точки locks в сравнительной серии.

| Шаг | p50 / p95 / p99, мс |
|---|---|
| queue_join | 36.75 / 134.99 / 197.62 |
| group | 86.84 / 301.70 / 483.83 |
| group_replay | 15.27 / 184.33 / 287.10 |
| order | 71.43 / 209.93 / 310.46 |
| pay | 492.48 / 1000.40 / 1207.16 |
| tickets | 6.37 / 93.40 / 184.29 |

k6 exit=99; 5xx/сеть=0.00%; успешных групп=98.50%; потерянных итераций=0; invariant-checker exit=0.

[Полная сводка](artifacts/friends-final/summary.json), [инварианты](artifacts/friends-final/invariants.txt), [metadata](artifacts/friends-final/metadata.json). Все результаты показаны раздельно; лучший p99 из повторов не выбирается вместо остальных.
