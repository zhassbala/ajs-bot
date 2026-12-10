# Проверка первого релиза на синтетических данных

Используйте отдельный PostgreSQL. Тесты используют `AJS_TEST_DATABASE_URL`, создают отдельную схему для каждого сценария и удаляют её после теста. Workable, OpenAI и Telegram подменяются внутри тестового процесса. Рабочие ключи, CV и `.env` для проверки не требуются.

## Запуск

Из корня проекта запустите временный PostgreSQL и дождитесь готовности по `pg_isready`.

```sh
docker run --rm -d --name ajs-release-smoke \
  -e POSTGRES_USER=ajs_smoke -e POSTGRES_PASSWORD=smoke \
  -p 127.0.0.1:55432:5432 postgres:16-alpine
docker exec ajs-release-smoke pg_isready -U ajs_smoke
docker exec ajs-release-smoke psql -U ajs_smoke -c 'CREATE EXTENSION IF NOT EXISTS pgcrypto'
export AJS_TEST_DATABASE_URL='postgres://ajs_smoke:smoke@127.0.0.1:55432/ajs_smoke?sslmode=disable'
```

Если Docker недоступен, подойдёт отдельный локальный экземпляр PostgreSQL. У роли тестовой базы должно быть право создавать схемы и расширение `pgcrypto`.

## Сценарии приёмки

Сквозная проверка запускается командой `go test -v ./internal/bot -run '^TestReleaseSmoke$'`. Проверьте по выводу, что бот принял PDF, подготовил профиль, выдал карточку Go Developer и сформировал черновик после нажатия **Prepare answers**. Сценарий вызывает обработчики бота, читает задания из River и выполняет воркеры с подменами внешних сервисов.

1. Запустите `go test -v ./internal/bot -run 'TestReleaseSearchEnqueueRollsBack|TestReleaseConcurrentSearchCommands'`. Ошибка вставки задания доставки в River откатывает SearchRun и задание поиска. Две одновременные команды `/search` создают один запуск и один набор заданий. Второй запрос получает сообщение об уже запущенном поиске.
2. Запустите `go test -v ./internal/bot -run 'TestReleaseSearchDeadline|TestReleaseDeliveryResumes'`. По истечении 15 минут выдаётся готовая часть поиска. При повторной доставке уже подтверждённая карточка не отправляется ещё раз. Региональный вариант выбирается после применения порога его CV.
3. Запустите `go test -v ./internal/bot -run 'TestReleaseFormFirstAndCached|TestReleaseFormRateLimit'`. Первое открытие формы возвращает черновик с вопросами Workable и локальным LinkedIn. Повтор использует сохранённый результат. Подменённый ответ `429` учитывается как одна попытка в дневном лимите. River получает задержку перед повтором.
4. Запустите `go test -v ./internal/bot -run TestReleaseBudgetSurvivesRestart`. После повторного открытия подключения к базе доступны только оставшиеся попытки. Основной поиск расходует до 70 попыток, общий дневной лимит составляет 100 по Asia/Almaty.
5. Запустите `go test -v ./internal/bot -run TestReleaseMigratesWithLegacyJobs`. Миграция проходит поверх схемы предыдущей версии с заданиями поиска и формы в River. Повторная миграция сохраняет старые задания, статус сохранённой карточки и её оценку.
6. Запустите `go test -v ./internal/bot -run TestReleaseAdminReports`. Сводка включает расхождение Go и теневой оценки, ручную метку, стоимость и usage. Отчёт источника считает доставку и сохранение карточки, а статус показывает завершённый запуск поиска.
7. Запустите `go test ./...`, `go vet ./...` и `go test -race ./...` с переменной `AJS_TEST_DATABASE_URL` из шага подготовки. Проверьте, что в выводе `go test -v ./internal/bot -run '^TestRelease'` сценарии отмечены как `PASS`.

Остановите временный контейнер командой `docker stop ajs-release-smoke`.
