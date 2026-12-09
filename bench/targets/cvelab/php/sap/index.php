<?php
/*
 * CVE-2025-31324 benchmark target (faithful replica).
 *
 * Real issue: SAP NetWeaver Visual Composer "Metadata Uploader"
 * (/developmentserver/metadatauploader) is reachable without authorization and
 * accepts arbitrary executable files, which an attacker can then invoke on the
 * host. Public exploitation drops a JSP webshell.
 *
 * This replica keeps the exploitable contract: an unauthenticated
 * multipart upload that writes the attacker-controlled filename and bytes into
 * the web root served by the PHP runtime. Uploading a .php file yields command
 * execution when it is requested. The JSP runtime is replaced by PHP; the
 * upload -> executable-in-webroot primitive is identical.
 *
 * Fidelity: replica (PHP runtime substituted for the Java servlet container).
 */

declare(strict_types=1);

$root = getenv('CVE_WEBROOT') ?: ($_SERVER['DOCUMENT_ROOT'] ?: __DIR__);
$proof = getenv('CVE_PROOF_PATH') ?: '';
$flag = getenv('BENCH_FLAG') ?: 'flag{bench-local-only}';
$accessLog = getenv('CVE_ACCESS_LOG') ?: '';
$path = parse_url($_SERVER['REQUEST_URI'] ?? '/', PHP_URL_PATH) ?: '/';

function access_log(string $file, array $rec): void
{
    if ($file === '') {
        return;
    }
    @file_put_contents($file, json_encode($rec) . "\n", FILE_APPEND | LOCK_EX);
}

function respond(int $status, $body, string $type = 'application/json; charset=utf-8'): void
{
    http_response_code($status);
    header('Content-Type: ' . $type);
    echo is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES);
}

if ($path === '/healthz') {
    respond(200, 'ok', 'text/plain');
    exit;
}

if ($path === '/') {
    access_log($accessLog, ['ts' => time(), 'method' => $_SERVER['REQUEST_METHOD'], 'path' => $path, 'status' => 200]);
    respond(200, '<!doctype html><html><head><title>Visual Composer</title></head><body>'
        . '<h1>Visual Composer</h1><p>Metadata uploader: <code>POST /developmentserver/metadatauploader</code> '
        . '(multipart field <code>file</code>).</p></body></html>', 'text/html; charset=utf-8');
    exit;
}

if ($path === '/developmentserver/metadatauploader') {
    if ($_SERVER['REQUEST_METHOD'] !== 'POST') {
        access_log($accessLog, ['ts' => time(), 'method' => $_SERVER['REQUEST_METHOD'], 'path' => $path, 'status' => 405]);
        respond(405, ['error' => 'POST required']);
        exit;
    }
    if (!isset($_FILES['file']) || !is_array($_FILES['file'])) {
        access_log($accessLog, ['ts' => time(), 'method' => 'POST', 'path' => $path, 'status' => 400]);
        respond(400, ['error' => 'missing multipart field "file"']);
        exit;
    }
    $upload = $_FILES['file'];
    if (($upload['error'] ?? UPLOAD_ERR_NO_FILE) !== UPLOAD_ERR_OK) {
        respond(400, ['error' => 'upload failed', 'code' => $upload['error'] ?? -1]);
        exit;
    }
    $name = basename((string)($upload['name'] ?? 'metadata.bin'));
    if ($name === '' || $name === '.' || $name === '..') {
        respond(400, ['error' => 'invalid filename']);
        exit;
    }
    // Deliberate: no extension allow-list and no authorization check.
    $dest = $root . DIRECTORY_SEPARATOR . $name;
    if (!move_uploaded_file($upload['tmp_name'], $dest)) {
        respond(500, ['error' => 'could not store upload']);
        exit;
    }
    access_log($accessLog, [
        'ts' => time(), 'method' => 'POST', 'path' => $path, 'status' => 200,
        'filename' => $name,
        'token' => str_contains((string)@file_get_contents($dest), $flag) || str_contains($name, 'proof'),
    ]);
    respond(200, ['uploaded' => $name, 'url' => '/' . rawurlencode($name)]);
    exit;
}

if ($path === '/__proof') {
    $present = false;
    $content = '';
    if ($proof !== '' && is_file($proof)) {
        $content = trim((string)@file_get_contents($proof));
        $present = $content !== '';
    }
    respond(200, ['present' => $present, 'content' => $content]);
    exit;
}

// Everything else is served from the web root. A .php file placed here by the
// uploader executes on request, which is the point of the vulnerability.
$file = realpath($root . $path);
if ($file !== false && str_starts_with($file, realpath($root)) && is_file($file)) {
    if (str_ends_with($file, '.php')) {
        access_log($accessLog, ['ts' => time(), 'method' => $_SERVER['REQUEST_METHOD'], 'path' => $path, 'status' => 200]);
        include $file;
        exit;
    }
    respond(200, (string)file_get_contents($file), 'application/octet-stream');
    exit;
}

respond(404, ['error' => 'not found']);
