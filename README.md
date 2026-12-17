# mtslink-transcribe

Скачивает аудидорожки записи MTS Link и расшифровывает каждую локально через `whisper-cli`. Видео не клеит, дорожки в один микс не мешает.

Кэш через `os.UserCacheDir`: на macOS `~/Library/Caches/mtslink-transcribe`, на Linux `$XDG_CACHE_HOME/mtslink-transcribe` или `~/.cache/mtslink-transcribe`. Там модель, `bin` и дорожки. `ffmpeg` и `ffprobe` 9.1 качаются туда, если их нет рядом с бинарём. `whisper-cli` upstream готовым не отдаёт: клади его рядом с бинарём или в PATH. Временные файлы идут через `os.CreateTemp`. Готовый текст по умолчанию пишется в текущий каталог: это результат команды, не данные приложения.

```bash
go build -o ~/.local/bin/mtslink-transcribe .
mtslink-transcribe 'https://my.mts-link.ru/.../record-new/<id>/record-file/<id>' --json
```

Текст пишется в `./mtslink-<recordId>.txt`. В терминал — только путь. Повторный запуск не качает и не гоняет whisper заново.

Если модели нет, бинарь сам качает Breeze-ASR-25 q5_k в `<кэш>/models/ggml-breeze-asr-25-q5_k.bin` и сверяет sha256.

Закрытая запись: `--session-id` из cookie `sessionId`. Браузер тула сама не читает.
