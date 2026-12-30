use reqwest::{redirect, Client, Method, Url};
use serde::Serialize;
use std::{collections::BTreeMap, time::Duration};

type Headers = BTreeMap<String, String>;
const DENIED: &str = "拾頁不允許這個後端網址或請求";
const LIMIT: usize = 16 * 1024 * 1024;

#[derive(Serialize)]
pub struct Reply {
    status: u16,
    headers: Headers,
    body: Vec<u8>,
}

fn endpoint(raw: &str) -> Result<Url, &'static str> {
    let url = Url::parse(raw).map_err(|_| DENIED)?;
    let local = matches!(url.host_str(), Some("127.0.0.1" | "[::1]" | "localhost"));
    if !(url.scheme() == "https" || (local && url.scheme() == "http"))
        || !url.username().is_empty()
        || url.password().is_some()
        || url.fragment().is_some()
    {
        return Err(DENIED);
    }
    Ok(url)
}

fn allowed(kind: &str, method: &str, path: &str) -> bool {
    match kind {
        "gleanleaf" => match (method, path) {
            (
                "GET",
                "/api/v1/feeds" | "/api/v1/articles" | "/api/v1/export" | "/api/v1/sync"
                | "/api/v1/status" | "/api/v1/devices",
            )
            | (
                "POST",
                "/api/v1/feeds" | "/api/v1/import" | "/api/v1/newsletter" | "/api/v1/ask"
                | "/api/v1/refresh" | "/api/v1/devices",
            ) => true,
            _ => match path.rsplit_once('/') {
                Some((resource, id)) if id.parse::<u64>().is_ok() && !id.starts_with('+') => {
                    matches!(
                        (method, resource),
                        ("GET", "/api/v1/articles")
                            | ("DELETE", "/api/v1/devices")
                            | ("PATCH" | "DELETE", "/api/v1/articles" | "/api/v1/feeds")
                    )
                }
                _ => false,
            },
        },
        "google" => match (method, path) {
            (
                "POST",
                "/accounts/ClientLogin"
                | "/reader/api/0/subscription/edit"
                | "/reader/api/0/edit-tag",
            )
            | (
                "GET",
                "/reader/api/0/token"
                | "/reader/api/0/subscription/list"
                | "/reader/api/0/unread-count",
            ) => true,
            ("GET", p) => p.starts_with("/reader/api/0/stream/contents/"),
            _ => false,
        },
        "fever" => method == "POST" && path.is_empty(),
        _ => false,
    }
}

pub fn prepare(
    base: &str,
    kind: &str,
    url: &str,
    method: &str,
    headers: Headers,
    body: Vec<u8>,
) -> Result<(String, reqwest::RequestBuilder), &'static str> {
    let root = endpoint(base)?;
    let target = endpoint(url)?;
    let prefix = if kind == "fever" {
        root.path()
    } else {
        root.path().trim_end_matches('/')
    };
    let path = target.path().strip_prefix(prefix).ok_or(DENIED)?;
    let lower = target.path().to_ascii_lowercase();
    if root.query().is_some()
        || root.origin() != target.origin()
        || root.as_str().len() > 512
        || lower.contains("%2e")
        || lower.contains("%5c")
        || lower.contains("%25")
        || prefix.contains('%')
        || !allowed(kind, method, path)
        || (kind == "fever" && !target.query_pairs().any(|(key, _)| key == "api"))
        || (method == "GET" && !body.is_empty())
        || body.len() > LIMIT
    {
        return Err(DENIED);
    }
    let client = Client::builder()
        .redirect(redirect::Policy::none())
        .no_proxy()
        .timeout(Duration::from_secs(60))
        .build()
        .map_err(|_| "無法建立連線")?;
    let mut request = client.request(
        Method::from_bytes(method.as_bytes()).map_err(|_| DENIED)?,
        target,
    );
    for (name, value) in headers {
        match name.to_ascii_lowercase().as_str() {
            "authorization" | "content-type" | "accept" => request = request.header(name, value),
            "x-reader" if value == "1" => (),
            _ => return Err(DENIED),
        }
    }
    if kind == "gleanleaf" && method != "GET" {
        request = request.header("X-Reader", "1");
    }
    Ok((format!("{kind}\n{root}"), request.body(body)))
}

pub async fn send(request: reqwest::RequestBuilder) -> Result<Reply, &'static str> {
    let mut response = request
        .send()
        .await
        .map_err(|_| "無法連上後端，請確認網址、網路和 TLS 憑證")?;
    let status = response.status();
    if status.is_redirection() {
        return Err("後端要求重新導向，請直接填寫最終網址");
    }
    let mut headers = Headers::new();
    if let Some(value) = response
        .headers()
        .get("content-type")
        .and_then(|h| h.to_str().ok())
    {
        headers.insert("content-type".into(), value.into());
    }
    let mut body = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|_| "讀取回應失敗")? {
        if body.len() + chunk.len() > LIMIT {
            return Err("RESPONSE_TOO_LARGE");
        }
        body.extend_from_slice(&chunk);
    }
    Ok(Reply {
        status: status.as_u16(),
        headers,
        body,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::{
        io::{Read, Write},
        net::TcpListener,
        thread,
    };

    #[test]
    fn restricts_destination_and_headers() {
        let base = "https://example.org/rss";
        for url in [
            "http://example.org/rss/api/v1/feeds",
            "https://example.org.evil.test/rss/api/v1/feeds",
            "https://example.org:8080/rss/api/v1/feeds",
            "https://name@example.org/rss/api/v1/feeds",
            "https://example.org/rss2/api/v1/feeds",
            "https://example.org/rss/api/v1/feeds#x",
            "https://example.org/rss/api/v1/../admin",
        ] {
            assert!(
                prepare(base, "gleanleaf", url, "GET", Headers::new(), vec![]).is_err(),
                "{url}"
            );
        }
        assert!(endpoint("http://192.168.0.1").is_err());
        assert!(endpoint("http://[::1]:8080").is_ok());
        for name in ["host", "cookie", "origin", "proxy-authorization"] {
            let headers = Headers::from([(name.into(), "x".into())]);
            assert!(prepare(
                base,
                "gleanleaf",
                &format!("{base}/api/v1/feeds"),
                "GET",
                headers,
                vec![]
            )
            .is_err());
        }
    }

    #[test]
    fn scopes_routes_by_protocol_and_method() {
        for (kind, method, path) in [
            ("gleanleaf", "GET", "/api/v1/articles?unread=1"),
            ("gleanleaf", "PATCH", "/api/v1/articles/45"),
            ("google", "POST", "/accounts/ClientLogin"),
            (
                "google",
                "GET",
                "/reader/api/0/stream/contents/user/-/state/com.google/reading-list",
            ),
            ("fever", "POST", "?api&items"),
        ] {
            let base = "https://example.org/reader";
            assert!(
                prepare(
                    base,
                    kind,
                    &format!("{base}{path}"),
                    method,
                    Headers::new(),
                    vec![]
                )
                .is_ok(),
                "{path}"
            );
        }
        assert!(!allowed("gleanleaf", "POST", "/api/v1/sync"));
        assert!(!allowed("google", "PATCH", "/api/v1/articles/9"));
        assert!(!allowed("fever", "POST", "/other"));
        assert!(allowed("gleanleaf", "DELETE", "/api/v1/devices/42"));
        assert!(!allowed("gleanleaf", "PATCH", "/api/v1/devices/42"));
        let base = "https://example.org/fever/";
        for (path, ok) in [
            ("/fever/?api&feeds", true),
            ("/fever?api", false),
            ("/fever/", false),
        ] {
            assert_eq!(
                prepare(
                    base,
                    "fever",
                    &format!("https://example.org{path}"),
                    "POST",
                    Headers::new(),
                    vec![]
                )
                .is_ok(),
                ok
            );
        }
    }

    #[tokio::test]
    async fn reports_oversized_responses_to_the_desktop_client() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let server = thread::spawn(move || {
            let (mut socket, _) = listener.accept().unwrap();
            let mut request = Vec::new();
            while !request.ends_with(b"\r\n\r\n") {
                let mut buf = [0; 1024];
                let n = socket.read(&mut buf).unwrap();
                assert!(n > 0);
                request.extend_from_slice(&buf[..n]);
            }
            let size = 16 * 1024 * 1024 + 1;
            write!(socket, "HTTP/1.1 200 OK\r\nContent-Length: {size}\r\n\r\n").unwrap();
            socket.write_all(&vec![0; size]).unwrap();
        });
        let (_, request) = prepare(
            &base,
            "gleanleaf",
            &format!("{base}/api/v1/sync"),
            "GET",
            Headers::new(),
            vec![],
        )
        .unwrap();
        let reply = send(request).await;
        server.join().unwrap();
        assert!(matches!(reply, Err("RESPONSE_TOO_LARGE")));
    }

    #[tokio::test]
    async fn sends_bytes_and_returns_http_errors_without_following_redirects() {
        for status in ["401 Unauthorized", "307 Temporary Redirect"] {
            let listener = TcpListener::bind("127.0.0.1:0").unwrap();
            let base = format!("http://{}", listener.local_addr().unwrap());
            let server = thread::spawn(move || {
                let (mut socket, _) = listener.accept().unwrap();
                let mut received = Vec::new();
                while !received.ends_with(&[0, 255]) {
                    let mut buf = [0; 1024];
                    let n = socket.read(&mut buf).unwrap();
                    assert!(n > 0);
                    received.extend_from_slice(&buf[..n]);
                }
                let text = String::from_utf8_lossy(&received).to_ascii_lowercase();
                assert!(text.contains("x-reader: 1\r\n"));
                assert!(text.contains("authorization: bearer test\r\n"));
                write!(socket,"HTTP/1.1 {status}\r\nLocation: /other\r\nContent-Type: text/plain\r\nSet-Cookie: private=x\r\nContent-Length: 3\r\n\r\nerr").unwrap();
            });
            let headers = Headers::from([("authorization".into(), "Bearer test".into())]);
            let (_, request) = prepare(
                &base,
                "gleanleaf",
                &format!("{base}/api/v1/import"),
                "POST",
                headers,
                vec![0, 255],
            )
            .unwrap();
            let reply = send(request).await;
            server.join().unwrap();
            if status.starts_with("307") {
                assert!(matches!(reply, Err(e) if e.contains("重新導向")));
            } else {
                let reply = reply.unwrap();
                assert_eq!(reply.status, 401);
                assert_eq!(reply.headers.len(), 1);
                assert_eq!(reply.body, b"err");
            }
        }
    }
}
