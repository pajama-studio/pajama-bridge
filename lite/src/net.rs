use super::*;
use rustls::{
    ClientConfig, ClientConnection, DigitallySignedStruct, Error, RootCertStore, SignatureScheme,
    StreamOwned,
    client::{
        danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier},
        verify_server_cert_signed_by_trust_anchor, verify_server_name,
    },
    crypto::{CryptoProvider, GetRandomFailed, WebPkiSupportedAlgorithms, verify_tls13_signature},
    pki_types::{CertificateDer, ServerName, UnixTime},
    server::ParsedCertificate,
};
use std::{
    net::{SocketAddr, TcpStream},
    sync::Arc,
    time::Duration,
};

// Only the algorithms used with the Ed25519 mailbox. The client never
// loads a signing key. Key exchange, record encryption and signature
// verification use the upstream ring/webpki implementations.
const ALG: WebPkiSupportedAlgorithms = WebPkiSupportedAlgorithms {
    all: &[webpki::ring::ED25519],
    mapping: &[(SignatureScheme::ED25519, &[webpki::ring::ED25519])],
};
#[derive(Debug)]
struct ClientOnly;
impl rustls::crypto::SecureRandom for ClientOnly {
    fn fill(&self, b: &mut [u8]) -> Result<(), GetRandomFailed> {
        ring::rand::SystemRandom::new()
            .fill(b)
            .map_err(|_| GetRandomFailed)
    }
}
impl rustls::crypto::KeyProvider for ClientOnly {
    fn load_private_key(
        &self,
        _: rustls::pki_types::PrivateKeyDer<'static>,
    ) -> Result<Arc<dyn rustls::sign::SigningKey>, Error> {
        Err(Error::NoCertificatesPresented)
    }
}
fn provider() -> CryptoProvider {
    CryptoProvider {
        cipher_suites: vec![rustls::crypto::ring::cipher_suite::TLS13_CHACHA20_POLY1305_SHA256],
        kx_groups: vec![rustls::crypto::ring::kx_group::X25519],
        signature_verification_algorithms: ALG,
        secure_random: &ClientOnly,
        key_provider: &ClientOnly,
    }
}
#[derive(Debug)]
struct Pinned(String);
impl ServerCertVerifier for Pinned {
    fn verify_server_cert(
        &self,
        cert: &CertificateDer<'_>,
        chain: &[CertificateDer<'_>],
        name: &ServerName<'_>,
        _: &[u8],
        now: UnixTime,
    ) -> Result<ServerCertVerified, Error> {
        if !chain.is_empty() || sha(cert.as_ref()) != self.0 {
            return Err(Error::InvalidCertificate(
                rustls::CertificateError::UnknownIssuer,
            ));
        }
        let mut roots = RootCertStore::empty();
        roots.add(cert.clone())?;
        let parsed = ParsedCertificate::try_from(cert)?;
        verify_server_cert_signed_by_trust_anchor(&parsed, &roots, chain, now, ALG.all)?;
        verify_server_name(&parsed, name)?;
        Ok(ServerCertVerified::assertion())
    }
    fn verify_tls12_signature(
        &self,
        _: &[u8],
        _: &CertificateDer<'_>,
        _: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, Error> {
        Err(Error::InvalidCertificate(
            rustls::CertificateError::BadSignature,
        ))
    }
    fn verify_tls13_signature(
        &self,
        msg: &[u8],
        cert: &CertificateDer<'_>,
        s: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, Error> {
        verify_tls13_signature(msg, cert, s, &ALG)
    }
    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        vec![SignatureScheme::ED25519]
    }
}

pub type Reader = BufReader<StreamOwned<ClientConnection, TcpStream>>;
pub struct Response {
    pub body: Reader,
    pub meta: String,
    pub size: Option<u64>,
}

pub fn addr(s: &str) -> R<SocketAddr> {
    if let Ok(SocketAddr::V4(a)) = s.parse::<SocketAddr>()
        && (a.ip().is_private() || a.ip().is_loopback())
        && a.port() != 0
        && s == a.to_string()
    {
        return Ok(SocketAddr::V4(a));
    }
    Err("invalid_address_or_name")
}
const NET: &str = "network_error";
const BAD: &str = "bad_response";

fn read_json(r: impl Read, size: Option<u64>) -> R<Value> {
    // Do not wait for TLS EOF after a complete length-delimited response.
    const LIMIT: u64 = 48 << 20;
    let n = size.unwrap_or(LIMIT);
    if n > LIMIT {
        return Err(BAD);
    }
    let mut body = r.take(n);
    let value = serde_json::from_reader(&mut body).map_err(|_| BAD)?;
    if size.is_some() && body.limit() != 0 {
        return Err(BAD);
    }
    Ok(value)
}

#[test]
fn exact_length_even_if_peer_resets_after_reply() {
    let json = br#"{"error":"unauthorized"}"#;
    let n = json.len() as u64;
    struct Reset;
    impl Read for Reset {
        fn read(&mut self, _: &mut [u8]) -> io::Result<usize> {
            Err(io::ErrorKind::ConnectionReset.into())
        }
    }
    let broken = Reset;
    let v = read_json(json.as_slice().chain(broken), Some(n)).unwrap();
    assert_eq!(server_error(&v), "unauthorized");
    assert_eq!(read_json(json.as_slice(), Some(n + 1)), Err(BAD));
    assert_eq!(read_json(json.as_slice(), Some(n - 1)), Err(BAD));
    assert_eq!(read_json(json.as_slice(), Some(u64::MAX)), Err(BAD));
}
fn server_error(v: &Value) -> &'static str {
    const CODES: &[&str] = &[
        "unauthorized",
        "invalid_invite",
        "forbidden",
        "not_found",
        "unknown_device",
        "id_conflict",
        "name_taken",
        "too_large",
        "busy",
        "invalid_request",
        "invalid_text",
        "invalid_name",
        "unsafe_filename",
        "invalid_query",
        "size_mismatch",
        "integrity_error",
        "storage_error",
        "corrupt_data",
        "cannot_revoke_host",
    ];
    CODES
        .iter()
        .copied()
        .find(|s| v["error"] == *s)
        .unwrap_or("server_error")
}
pub fn request(v: &Value, op: &str, meta: &str, size: u64, mut src: impl Read) -> R<Response> {
    let a = addr(field(v, "Address")?)?;
    let config = ClientConfig::builder_with_provider(Arc::new(provider()))
        .with_protocol_versions(&[&rustls::version::TLS13])
        .code(BAD)?
        .dangerous()
        .with_custom_certificate_verifier(Arc::new(Pinned(field(v, "Pin")?.into())))
        .with_no_client_auth();
    let mut tls = ClientConnection::new(Arc::new(config), a.ip().into()).code(BAD)?;
    let mut sock = TcpStream::connect_timeout(&a, Duration::from_secs(5)).code(NET)?;
    #[cfg(feature = "tray")]
    if op == "wait" {
        listener::register_wait(&sock)?;
    }
    sock.set_nodelay(true).code(NET)?;
    sock.set_read_timeout(Some(Duration::from_secs(5)))
        .code(NET)?;
    sock.set_write_timeout(Some(Duration::from_secs(30)))
        .code(NET)?;
    // Complete certificate verification before writing any credential bytes.
    while tls.is_handshaking() {
        tls.complete_io(&mut sock).map_err(|e| {
            if e.kind() == io::ErrorKind::InvalidData {
                "untrusted_server"
            } else {
                NET
            }
        })?;
    }
    sock.set_read_timeout(Some(Duration::from_secs(150)))
        .code(NET)?;
    let mut s = StreamOwned::new(tls, sock);
    let header = format!(
        "POST /v1/{op} HTTP/1.0\r\nHost: {a}\r\nConnection: close\r\nBridge-Device: {}\r\nAuthorization: Bearer {}\r\nBridge-Meta: {meta}\r\nContent-Length: {size}\r\n\r\n",
        field(v, "Name")?,
        field(v, "Token")?
    );
    s.write_all(header.as_bytes()).code(NET)?;
    let mut buf = [0u8; 65536];
    let mut left = size;
    while left > 0 {
        let n = left.min(buf.len() as u64) as usize;
        src.read_exact(&mut buf[..n]).code("file_changed")?;
        s.write_all(&buf[..n]).code(NET)?;
        left -= n as u64;
    }
    s.flush().code(NET)?;
    let mut r = BufReader::new(s);
    let mut head = Vec::new();
    while !head.ends_with(b"\r\n\r\n") {
        if head.len() >= 8192
            || r.by_ref()
                .take(8192)
                .read_until(b'\n', &mut head)
                .code(NET)?
                == 0
        {
            return Err(NET);
        }
    }
    let mut fields = [httparse::EMPTY_HEADER; 32];
    let mut resp = httparse::Response::new(&mut fields);
    if !resp.parse(&head).code(BAD)?.is_complete() {
        return Err(BAD);
    }
    let mut meta = String::new();
    let mut size = None;
    for h in resp.headers.iter() {
        let s = std::str::from_utf8(h.value).code(BAD)?;
        if h.name.eq_ignore_ascii_case("Bridge-Meta") {
            meta = s.into()
        }
        if h.name.eq_ignore_ascii_case("Content-Length") {
            size = Some(s.parse().code(BAD)?)
        }
        if h.name.eq_ignore_ascii_case("Transfer-Encoding") {
            return Err(BAD);
        }
    }
    if resp.code != Some(200) {
        return Err(server_error(&read_json(r, size)?));
    }
    Ok(Response {
        body: r,
        meta,
        size,
    })
}
pub fn call(v: &Value, op: &str, q: &Value) -> R<Value> {
    let data = q.to_string();
    let response = request(v, op, "", data.len() as u64, data.as_bytes())?;
    let page = read_json(response.body, response.size)?;
    if q["before"].as_u64().unwrap_or(0) > 0 && page["before"] != q["before"] {
        return Err("upgrade_host");
    }
    Ok(page)
}
pub fn send(v: &Value, m: &Value, mut source: impl Read + Seek) -> R<Value> {
    let header = encode(m);
    let size = number(m, "size")?;
    let pos = source.stream_position().code("read_failed")?;
    for i in 0..=6 {
        source.seek(io::SeekFrom::Start(pos)).code("read_failed")?;
        let mut body = source.by_ref().take(size);
        match request(v, "send", &header, size, &mut body) {
            // A full upload queue can close TLS with an unread body before
            // the client sees HTTP 429. Retry the identical upload with the
            // busy budget only after sending started, not on dial failure.
            Err(NET) if i < 3 => std::thread::sleep(Duration::from_millis(80 << i)),
            Err(NET) if i < 6 && body.limit() < size && m["file"].is_string() => {
                std::thread::sleep(Duration::from_millis(50 << i))
            }
            Err("busy") if i < 6 => std::thread::sleep(Duration::from_millis(50 << i)),
            result => {
                let response = result?;
                let reply = read_json(response.body, response.size)?;
                for k in ["id", "to", "file", "size", "sha256"] {
                    if reply[k] != m[k] {
                        return Err(BAD);
                    }
                }
                if reply["from"] != v["Name"] || number(&reply, "seq")? == 0 {
                    return Err(BAD);
                }
                return Ok(reply);
            }
        }
    }
    Err("busy")
}
