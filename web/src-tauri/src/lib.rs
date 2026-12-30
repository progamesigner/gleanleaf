#[cfg(any(feature = "shell", test))]
mod transport;

#[cfg(feature = "shell")]
use std::collections::BTreeMap;
#[cfg(feature = "shell")]
use tauri_plugin_dialog::{DialogExt, MessageDialogButtons};
#[cfg(feature = "shell")]
use tokio::sync::Mutex;

#[cfg(feature = "shell")]
#[tauri::command]
async fn backend_request(
    app: tauri::AppHandle,
    selection: tauri::State<'_, Mutex<Option<String>>>,
    base: String,
    kind: String,
    url: String,
    method: String,
    headers: BTreeMap<String, String>,
    body: Vec<u8>,
) -> Result<transport::Reply, &'static str> {
    let (scope, request) = transport::prepare(&base, &kind, &url, &method, headers, body)?;
    let mut selected = selection.lock().await;
    if selected.as_ref() != Some(&scope) {
        let message = format!("允許拾頁傳送登入資訊和閱讀資料到以下服務嗎？\n\n{scope}");
        let confirmed = tauri::async_runtime::spawn_blocking(move || {
            app.dialog()
                .message(message)
                .title("拾頁連線確認")
                .buttons(MessageDialogButtons::OkCancel)
                .blocking_show()
        })
        .await
        .map_err(|_| "無法確認後端網址")?;
        if !confirmed {
            return Err("已取消連線");
        }
        *selected = Some(scope);
    }
    drop(selected);
    transport::send(request).await
}

#[cfg(feature = "shell")]
#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .manage(Mutex::new(None::<String>))
        .invoke_handler(tauri::generate_handler![backend_request])
        .run(tauri::generate_context!())
        .expect("無法啟動拾頁");
}
