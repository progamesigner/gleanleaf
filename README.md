# 拾頁 Gleanleaf

拾頁是單人使用的本機閱讀器。可以訂閱 RSS 和 Atom、追蹤公開網頁的文字變化，也可以手動匯入電子報。訂閱、文章和已讀狀態都存在本機 SQLite 資料庫。

## 在這台電腦啟動

需要 Python 3.12 以上。解開原始碼套件後，在專案根目錄用 Bash 或 Zsh 執行以下指令。

```sh
python3 -m venv .venv
source .venv/bin/activate
python -m pip install -r requirements.txt
umask 077
export RSS_PASSWORD="$(python -c 'import getpass; print(getpass.getpass("拾頁密碼 "))')"
python app.py
```

開啟 [拾頁](http://127.0.0.1:8080/)，以帳號 `reader` 和剛輸入的密碼登入。按 Ctrl+C 停止服務。下次開新終端機時，重新啟用虛擬環境、設定密碼並執行 `python app.py` 即可。密碼由環境變數提供，留白時服務不會啟動。

| 環境變數 | 預設值 | 用途 |
| --- | --- | --- |
| `RSS_PASSWORD` | 必填 | HTTP Basic 密碼 |
| `RSS_DB` | 專案內的 `instance/reader.sqlite3` | 資料庫路徑，建議用絕對路徑 |
| `RSS_PORT` | `8080` | 本機連接埠 |

請用單一 `python app.py` 行程啟動。這個入口會一起啟動 Waitress 和排程，綁定 `127.0.0.1`。HTTP Basic 透過本機 HTTP 傳送，請勿直接對外開放或轉送連接埠。所有頁面與 API 都需要登入。寫入請求還需要 `X-Reader: 1`，瀏覽器送出的 Origin 必須與服務相同。

## 搬移訂閱與閱讀

1. 匯入 OPML 後，檢查新增、重複和失敗筆數。拾頁會保留巢狀資料夾，用 `/` 分隔每一層。相同類型、網址與 CSS 選擇器只加入一次，重複匯入不會搬動原有訂閱。
2. 手動更新一次，查看各來源的未讀數、最後檢查時間和錯誤。更新失敗時仍會保留舊文章與上次成功時間。讀過的文章可以改回未讀。刪除訂閱會連同文章一起刪除。
3. 匯出 OPML 可搬移訂閱清單。拾頁會額外寫入更新間隔、網頁選擇器和電子報類型，其他閱讀器可能略過這些欄位。文章、已讀狀態、標籤和註記不會隨 OPML 搬移。要保留拾頁的閱讀進度，請備份資料庫。

啟動時排程會檢查到期的來源，每輪結束後等一分鐘再檢查。預設每 60 分鐘更新，範圍為 5 到 525600 分鐘。手動更新會略過間隔限制，並等這輪完成才回覆。同時最多抓取 5 個不同主機，同一來源主機依序抓取。每批累積 15 個來源、約 2 MiB 文章資料或等待 2 秒，任一條件達成就寫入資料庫，最後一批會在更新結束時寫入。更新期間再按更新會收到 HTTP 409，稍後再試即可。遠端下載限時 15 秒，內容上限 5 MiB。上傳請求含表單上限 10 MiB。

- **網頁**　只追蹤允許自動讀取的公開頁面。可用 CSS 選擇器指定文章區塊，留空會比較整頁可見文字。拾頁不執行網頁 JavaScript。連續相同的文字只留一篇，改回舊內容也會記錄。四個實際網站仍需逐一確認授權、選擇器和更新頻率。
- **電子報**　從郵件軟體另存單封 `.eml` 再匯入。拾頁不連信箱，也不需要郵件帳密。重複匯入同一封只留一篇。刪除後仍可能在舊備份中找到內容。
- **Facebook**　目前不支援，因此這個來源需另行閱讀。尚未確認有授權且穩定的取得方式。請勿提供登入 Cookie 或私人工作階段。

## 備份與還原

資料庫使用 SQLite WAL，並設定 `synchronous=FULL`。請存放在本機持久磁碟，避免使用網路共享目錄或記憶體磁碟。服務運作時，已提交的資料可能還在 `-wal` 檔案中，請使用備份指令，單獨複製主檔可能遺失資料。

使用同一個虛擬環境。如有自訂 `RSS_DB`，備份時要指向正在使用的資料庫。以下指令會建立一份有時間戳記的 SQLite 快照，可在服務運作時執行。

```sh
umask 077
snapshot="$HOME/gleanleaf-$(date +%Y%m%d-%H%M%S).sqlite3"
python backup.py backup "$snapshot"
```

還原時請先停止原服務。以下範例沿用上一步的 `snapshot`，將資料還原到新路徑，保留舊資料庫以便回復。

```sh
export RSS_DB="$HOME/gleanleaf-restored.sqlite3"
python backup.py restore "$snapshot" && python app.py
```

兩個指令都會拒絕覆寫現有檔案，並檢查 SQLite 完整性與外鍵。登入後核對資料夾、更新間隔、文章和已讀狀態。確認無誤後，往後啟動時沿用新的 `RSS_DB`。要切回原檔，停止服務後重新指定原路徑，使用預設路徑則執行 `unset RSS_DB`。

資料庫、快照和 OPML 可能含有私人訂閱網址。請限制檔案權限，將備份存放在加密磁碟，避免把檔案、完整網址或密碼貼到日誌和問題回報。密碼不會寫入備份。文章與歷史版本會持續累積，請定期查看磁碟用量。評估自架成本時，記下主機、電費、備份空間和維護工時，等實際來源驗證完成後再與續訂報價比較。

## 離線驗收與打包

```sh
python -m pip install pytest
python -m pytest -q
python -m acceptance.check
```

測試會建立暫存資料庫，檢查 50 和 150 個來源的 OPML 往返、重啟後的閱讀狀態，以及備份與還原。另見[離線驗收說明](acceptance/README.md)，其中列出 150 個來源、3,000 篇文章的計時方式與預期結果。

要驗證桌面和手機版，請在已備妥 Chromium 系統相依套件的環境執行以下指令。第一輪使用模擬 API，第二輪會啟動暫時的本機 Flask 服務，使用合成文章測試匯入、閱讀和管理訂閱。

```sh
python -m pip install playwright
python -m playwright install chromium
python browser/check.py
python browser/check.py --real
```

在 Git 工作目錄執行 `make package`，會把目前提交的程式、前端、相依套件清單、測試和文件打包成 `gleanleaf.zip`。套件不含虛擬環境或使用中的資料庫。安裝時需要連線下載 Python 套件。
