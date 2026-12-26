# Наборы правил для Shadowrocket

[English](README.md)

[![Статус обновления](https://github.com/sub-kek/shadowrocket-lists/actions/workflows/update.yml/badge.svg)](https://github.com/sub-kek/shadowrocket-lists/actions/workflows/update.yml)
[![Лицензия MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Готовые наборы доменных правил для Shadowrocket на основе [V2Fly domain-list-community](https://github.com/v2fly/domain-list-community). Списки задают условия совпадения. Политику маршрутизации вы выбираете при добавлении каждого списка.

## Быстрый старт

1. Скопируйте RAW-ссылку из каталога ниже.
2. В активной конфигурации Shadowrocket добавьте правило типа `RULE-SET`, вставьте ссылку и выберите политику, например `PROXY`, `DIRECT` или `REJECT`.
3. Разместите более конкретные правила выше общих и оставьте `FINAL` последним. В настройках глобальной маршрутизации выберите режим **Config**.

Можно также вставить эти правила в раздел `[Rule]` вашей конфигурации. Если вы используете `FINAL` из примера, удалите прежнее правило `FINAL`. Перед использованием `PROXY` добавьте и выберите свой прокси-сервер.

```ini
[Rule]
RULE-SET,https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/category-ads-all.list,REJECT
RULE-SET,https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/youtube.list,PROXY
FINAL,DIRECT
```

В этом примере соединения с рекламными доменами отклоняются. Остальные подключения к доменам YouTube идут через прокси, а весь прочий трафик идёт напрямую. Блокировка по домену может затронуть общие серверы разных служб. При необходимости добавьте исключения выше блокирующего правила.

### Популярные наборы правил

| Набор | Прямая RAW-ссылка |
| --- | --- |
| Реклама | [category-ads-all.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/category-ads-all.list) |
| YouTube | [youtube.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/youtube.list) |
| Telegram | [telegram.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/telegram.list) |
| Apple Music | [apple-music.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/apple-music.list) |
| Google | [google.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/google.list) |
| Россия | [category-ru.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/category-ru.list) |

Откройте [полный каталог наборов](shadowrocket/) или [каталог в формате JSON](shadowrocket/manifest.json). Списки находятся в каталоге `shadowrocket/` в ветке `master`.

### Наборы по атрибутам

В набор по атрибуту входят записи с указанной меткой V2Fly. Такие списки подключаются через `RULE-SET` так же, как и основные.

| Набор | Прямая RAW-ссылка |
| --- | --- |
| Реклама Google | [google/ads.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/google/ads.list) |
| Google `@cn` | [google/cn.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/google/cn.list) |
| Apple `@cn` | [apple/cn.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/apple/cn.list) |
| Телеметрия Microsoft | [microsoft/telemetry.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/microsoft/telemetry.list) |

Атрибут `@!cn` — это самостоятельная метка V2Fly. В список `!cn.list` входят записи, явно помеченные ею. В исходных директивах включения V2Fly использует `@-cn` для отбора записей без `@cn` и применяет этот фильтр при подготовке релиза.

### Примеры конфигураций

- [Минимальная](examples/minimal.conf) направляет YouTube через прокси, а остальной трафик — напрямую.
- [Блокировка рекламы](examples/ads.conf) применяет `REJECT` к рекламным доменам, а остальной трафик направляет напрямую.
- [Россия](russia-example.cfg) направляет перечисленные локальные имена и диапазоны адресов напрямую, отбрасывает рекламный трафик с помощью `REJECT-DROP`, затем напрямую направляет подключения к доменам из списка России и совпадения `GEOIP,RU`. Остальной трафик идёт через прокси. Правила адресов с `no-resolve` используют IP, уже известный Shadowrocket. Для GEOIP нужна база IP-адресов приложения, при этом может потребоваться DNS-запрос.
- [Россия, выборочный прокси](examples/russia-selective.conf) направляет YouTube и Telegram через прокси, а остальной трафик — напрямую.

Примеры содержат раздел `[Rule]`. Объедините его со своей конфигурацией, чтобы сохранить настройки DNS, резервного DNS и IPv6. Пример для России направляет трафик к отдельным частным диапазонам IPv4 и IPv6 через правила маршрутизации. Исключения TUN настраиваются отдельно. Сохраните их, если они нужны в вашей сети. См. [руководство сообщества Shadowrocket по настройке](https://github.com/free-nodes/shadowrocket/blob/main/docs/shadowrocket_manual.md).

## Как формируются списки

| V2Fly | Shadowrocket | Совпадение |
| --- | --- | --- |
| `full:` | `DOMAIN` | Точное имя хоста |
| `domain:` | `DOMAIN-SUFFIX` | Домен и его поддомены |
| `keyword:` | `DOMAIN-KEYWORD` | Подстрока в имени хоста |

Генератор загружает `dlc.dat_plain.yml` и его контрольную сумму SHA-256 из одного [релиза V2Fly](https://github.com/v2fly/domain-list-community/releases/latest). YAML формируется из скомпилированного `dlc.dat` и содержит уже обработанные включения и связи между списками, а также метки для отбора записей по атрибутам. Генератор сначала отбирает записи по метке, затем удаляет дубликаты и точные либо суффиксные правила, уже покрытые доменным суффиксом с учётом границ меток DNS. Дубликаты правил по подстроке удаляются отдельно. Списки сортируются по значению совпадения, затем по типу правила.

Правила V2Fly `regexp:` сопоставляются с именем хоста. В Shadowrocket задокументированы регулярные выражения для URL и [шаблоны имён хостов](https://t.me/s/ShadowrocketNews/966). URL проверяется по другим условиям, а описанный синтаксис шаблонов не позволяет гарантировать эквивалентность выражениям V2Fly. Такие выражения пропускаются и учитываются в манифесте, даже если для комбинации не удалось сформировать список.

Обновление в GitHub Actions запланировано ежедневно на **20:00 UTC**. Его также можно запустить вручную. Публикация выполняется после проверок Go-кода, генерации во временном каталоге и проверки результатов.

## Локальная генерация

Установите версию Go из [go.mod](go.mod) или более новую поддерживаемую версию. В корне репозитория выполните `go run .`, чтобы обновить `shadowrocket/`. Для генерации в другом каталоге или работы без сети с сохранённым YAML-файлом V2Fly:

```sh
go run . --output ./preview
go run . --source ./dlc.dat_plain.yml --output ./preview
go run . --validate --output ./preview
```

Используйте отдельный каталог для результатов. При успешной генерации каталог заменяется целиком, а устаревшие файлы удаляются. Если исходные данные, генерация или проверка приводят к ошибке, прежние результаты сохраняются. Если процесс завершился во время замены каталога, рядом могут остаться резервная копия `.<output>-stage-*/previous` и каталог блокировки `<output>.lock`. Если итоговый каталог отсутствует, восстановите копию перед удалением блокировки. Удаляйте блокировку только после того, как убедитесь, что генератор остановлен.

### Параметры командной строки

| Параметр | Действие |
| --- | --- |
| `--source FILE` | Читает локальный YAML-файл V2Fly. Манифест указывает локальный источник и вычисленную контрольную сумму. |
| `--release TAG` | Загружает указанный релиз V2Fly вместо последнего. |
| `--output DIR` | Задаёт отдельный каталог для результатов. По умолчанию `shadowrocket`. |
| `--validate` | Проверяет существующий манифест и списки без доступа к сети. |
| `--verbose` | Выводит статистику для каждого сформированного или пропущенного набора. |
| `--max-drop PERCENT` | Задаёт допустимое снижение числа правил или наборов. По умолчанию 20%. Проверка применяется к основным спискам и к итоговым показателям. |
| `--allow-large-drop` | Позволяет пропустить проверку снижения после анализа изменений в V2Fly. Такой же параметр доступен при ручном запуске обновления. |
| `--help` | Показывает справку. |

### Тестирование

```sh
gofmt -l *.go
go vet ./...
go test ./...
go test -race ./...
go build -o ./shadowrocket-lists .
```

Модульные тесты используют фиксированные данные и локальный HTTP-сервер. Для отдельной проверки релиза V2Fly сформируйте списки в новом каталоге и запустите для него `--validate`.

### Манифест

В [`shadowrocket/manifest.json`](shadowrocket/manifest.json) указаны версия схемы, источник, тег релиза для проверенной загрузки V2Fly и SHA-256 исходных данных. Для каждого набора приводятся относительный путь, размер в байтах, контрольная сумма, число правил по типам и число пропущенных регулярных выражений. Для наборов по атрибуту указываются категория и точное имя метки. Наборы, в которых были только регулярные выражения, перечислены в `omitted_rulesets`. Итоги суммируются по всем спискам. Правило, попавшее и в основной список, и в список по атрибуту, учитывается в обоих. При одинаковых исходных данных и параметрах манифест и списки воспроизводятся побайтно.

## Авторы и лицензии

Генератор создан **sub-kek** и распространяется по [лицензии MIT](LICENSE). Данные взяты из [V2Fly domain-list-community](https://github.com/v2fly/domain-list-community). Его лицензия MIT и уведомление об авторских правах приведены в [NOTICE](NOTICE).
