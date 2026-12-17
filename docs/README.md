# Documentation index

This repository owns user/profile architecture and its HTTP, NATS, database, and OpenAPI contracts.

- [Architecture](architecture.md)
- [HTTP](http-contract.md)
- [Messaging](messaging-contract.md)
- [Database](database-contract.md)
- [OpenAPI](openapi.yaml)
- [Native macOS development](native-development.md)

### ERL-86 · Student в TEST

Только сборка `erl_student_test` содержит `pkg/erlstudent.Open`. Владелец
передаёт действующий допуск #87, независимую проверку изоляции и полномочий,
проверку роли student по UUID и закрытый Unix listener `api.sock` в каталоге
владельца с правами 0700. Для сокета нужны права 0600. Вызывать `Serve`
можно только в отдельном доверенном процессе TEST. У обычных серверов
публичные маршруты не меняются.

`Attest` подписывает только текущую локально согласованную область допуска.
Каждому запросу соответствует новое значение challenge. Поле run_id равно
первым 32 шестнадцатеричным знакам SHA-256 компактного массива JSON
`["erl-student-<action>.v1",plan_sha256,lease_sha256]`, где action берётся из
подписанного Grant. Для чтения используется reuse. При смене статуса
требуется новое чтение с актуальным статусом. Запрос не задаёт ключи,
пул БД, одобрение, почту или пароль.
User принимает activate только для NEW_USER. Владелец выделяет постоянный приватный каталог решений для всех процессов стенда. Захват решения необратим. Запись меняет ровно одну строку с проверкой UUID, адреса, статуса и профиля. При потере ответа допускается только сверка.
