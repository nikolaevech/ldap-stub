# ldap-stub

Высокопроизводительная LDAP-заглушка для нагрузочного тестирования.  
Принимает **любые** LDAP-операции и всегда отвечает `resultCode=0 (success)`.  
Search возвращает 0 записей + `SearchResultDone(success)`.

## Поддерживаемые операции

| Операция          | Ответ                             |
|-------------------|-----------------------------------|
| Bind              | BindResponse(success)             |
| Unbind            | нет ответа (RFC 4511)             |
| Search            | SearchResultDone(success, 0 entires) |
| Modify            | ModifyResponse(success)           |
| Add               | AddResponse(success)              |
| Delete            | DeleteResponse(success)           |
| ModifyDN          | ModifyDNResponse(success)         |
| Compare           | CompareResponse(compareTrue)      |
| Abandon           | нет ответа (RFC 4511)             |
| Extended          | ExtendedResponse(success)         |

## Быстрый старт

### Через docker-compose (рекомендуется)

```bash
docker compose up -d --build
```

### Вручную (bare metal / VM)

```bash
# Сборка
go build -ldflags="-s -w" -o ldap-stub ./cmd/ldap-stub/

# Запуск (порт 389 требует root, либо используй 1389)
sudo ./ldap-stub --addr=:389

# Непривилегированный порт
./ldap-stub --addr=:1389
```

### Флаги

| Флаг       | По умолчанию | Описание                                |
|------------|--------------|-----------------------------------------|
| `--addr`   | `:389`       | Адрес и порт для прослушивания          |
| `--log`    | `false`      | Логировать каждый запрос (снижает RPS)  |

## Настройка хоста для 300k RPS

```bash
# /etc/sysctl.d/99-ldap-stub.conf
net.core.somaxconn          = 65535
net.ipv4.tcp_max_syn_backlog = 65535
net.ipv4.tcp_tw_reuse        = 1
net.ipv4.tcp_fin_timeout     = 10
net.core.rmem_max            = 16777216
net.core.wmem_max            = 16777216

# Применить
sysctl -p /etc/sysctl.d/99-ldap-stub.conf

# Лимиты файлов для процесса
ulimit -n 1048576
```

## Проверка работы

```bash
# ldapsearch (любой результат с code 0 = OK)
ldapsearch -x -H ldap://127.0.0.1:389 -b "dc=test,dc=local" "(uid=*)"

# ldapwhoami
ldapwhoami -x -H ldap://127.0.0.1:389 -D "cn=admin,dc=test,dc=local" -w anypass
```

## Архитектура производительности

```
 Accept goroutine
      │
      ▼ (per connection)
 handle goroutine ──► readFull (zero-copy BER parse)
                  ──► buildResult (pre-encoded response)
                  ──► conn.Write
```

- **Без heap alloc** в hot path (буфер переиспользуется per-connection)
- **GOMAXPROCS = NumCPU** — все ядра задействованы
- **Нет блокировок** между goroutines — каждое соединение изолировано
- Размер бинарника: ~2 MB (scratch-образ Docker ~2 MB)

## Масштабирование выше 300k RPS

Если одного инстанса не хватает — запусти несколько за балансером:

```yaml
# docker-compose.yml — несколько инстансов
services:
  ldap-stub-1:
    image: ldap-stub:latest
    ports: ["1389:389"]
  ldap-stub-2:
    image: ldap-stub:latest
    ports: ["1390:389"]
  ldap-stub-3:
    image: ldap-stub:latest
    ports: ["1391:389"]
```

Envoy / HAProxy направляет upstream на `:1389`, `:1390`, `:1391`.
