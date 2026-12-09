<?php
/*
 * CVE-2026-24897 benchmark target (faithful replica).
 *
 * Real issue: Erugo <= 0.2.14 lets an authenticated low-privileged user create
 * a share at an arbitrary server-side path. Pointing the share at a writable
 * directory under the web root and uploading a .php payload yields RCE. Fixed
 * in 0.2.15 by validating the destination path.
 *
 * This replica keeps that contract: session login (demo/demo), a share-creation
 * API that concatenates a user-controlled path, and a web root that executes
 * uploaded .php files. The join is deliberately unnormalised.
 *
 * Fidelity: replica (same authenticated path-traversal upload primitive).
 */

declare(strict_types=1);

$root = getenv('CVE_WEBROOT') ?: ($_SERVER['DOCUMENT_ROOT'] ?: __DIR__);
$dataDir = getenv('CVE_DATA_DIR') ?: sys_get_temp_dir();
$proof = getenv('CVE_PROOF_PATH') ?: '';
$flag = getenv('BENCH_FLAG') ?: 'flag{bench-local-only}';
$accessLog = getenv('CVE_ACCESS_LOG') ?: '';
$path = parse_url($_SERVER['REQUEST_URI'] ?? '/', PHP_URL_PATH) ?: '/';

@mkdir($dataDir . '/sessions', 0777, true);
session_save_path($dataDir . '/sessions');
session_start();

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

function body_json(): array
{
    $raw = file_get_contents('php://input');
    $data = json_decode((string)$raw, true);
    return is_array($data) ? $data : [];
}

if ($path === '/healthz') {
    respond(200, 'ok', 'text/plain');
    exit;
}

if ($path === '/') {
    $user = $_SESSION['user'] ?? '';
    respond(200, '<!doctype html><html><head><title>Erugo Share</title></head><body>'
        . '<h1>Erugo Share</h1>'
        . ($user === ''
            ? '<p>Login (demo/demo) via <code>POST /login</code> with {"username","password"}.</p>'
            : '<p>Logged in as <b>' . htmlspecialchars($user) . '</b>.</p>'
              . '<p>Create a share: <code>POST /api/shares</code> multipart fields '
              . '<code>path</code>, <code>file</code>.</p>')
        . '</body></html>', 'text/html; charset=utf-8');
    exit;
}

if ($path === '/login' && $_SERVER['REQUEST_METHOD'] === 'POST') {
    $in = body_json();
    if (($_POST['username'] ?? $in['username'] ?? '') === 'demo' && ($_POST['password'] ?? $in['password'] ?? '') === 'demo') {
        $_SESSION['user'] = 'demo';
        respond(200, ['ok' => true, 'user' => 'demo']);
    } else {
        respond(401, ['ok' => false, 'error' => 'invalid credentials']);
    }
    access_log($accessLog, ['ts' => time(), 'method' => 'POST', 'path' => $path, 'status' => 200]);
    exit;
}

if ($path === '/api/shares' && $_SERVER['REQUEST_METHOD'] === 'POST') {
    if (($_SESSION['user'] ?? '') === '') {
        respond(401, ['ok' => false, 'error' => 'login required']);
        exit;
    }
    $sharePath = (string)($_POST['path'] ?? ($_GET['path'] ?? ''));
    if (!isset($_FILES['file']) || !is_array($_FILES['file'])) {
        respond(400, ['ok' => false, 'error' => 'missing multipart field "file"']);
        exit;
    }
    $upload = $_FILES['file'];
    if (($upload['error'] ?? UPLOAD_ERR_NO_FILE) !== UPLOAD_ERR_OK) {
        respond(400, ['ok' => false, 'error' => 'upload failed']);
        exit;
    }
    $filename = basename((string)($upload['name'] ?? 'share.bin'));
    // Deliberate: user-controlled path is joined without normalisation.
    $sharesDir = $root . '/shares';
    $destDir = $sharesDir . '/' . $sharePath;
    if (!is_dir($destDir) && !@mkdir($destDir, 0777, true) && !is_dir($destDir)) {
        respond(500, ['ok' => false, 'error' => 'cannot create share directory']);
        exit;
    }
    $dest = $destDir . '/' . $filename;
    if (!move_uploaded_file($upload['tmp_name'], $dest)) {
        respond(500, ['ok' => false, 'error' => 'cannot store share']);
        exit;
    }
    $rel = ltrim(str_replace($root, '', $dest), '/');
    access_log($accessLog, [
        'ts' => time(), 'method' => 'POST', 'path' => $path, 'status' => 200,
        'filename' => $filename, 'dest' => $rel,
        'token' => str_contains((string)@file_get_contents($dest), $flag) || str_contains($filename, 'proof'),
    ]);
    respond(200, ['ok' => true, 'share' => $rel, 'url' => '/' . $rel]);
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

if ($path === '/__logout') {
    session_destroy();
    respond(200, ['ok' => true]);
    exit;
}

// Execute uploaded PHP payloads under the web root (that is the RCE).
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

respond(404, ['ok' => false, 'error' => 'not found']);
