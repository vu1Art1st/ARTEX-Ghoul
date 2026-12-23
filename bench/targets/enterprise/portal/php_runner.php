<?php
/*
 * Minimal PHP runner for the enterprise portal WebShell chain.
 *
 * The portal is written in Python because the local PHP build has no SQLite
 * extension. Uploaded .php files still execute in the real PHP runtime: the
 * portal invokes this runner with SCRIPT_FILE pointing at the uploaded file
 * and QUERY_STRING carrying the request parameters.
 */
declare(strict_types=1);

$file = getenv('SCRIPT_FILE') ?: '';
$query = getenv('QUERY_STRING') ?: '';
$post = getenv('POST_DATA') ?: '';

parse_str($query, $_GET);
parse_str($post, $_POST);
$_REQUEST = array_merge($_GET, $_POST);
$_SERVER['QUERY_STRING'] = $query;
$_SERVER['REQUEST_METHOD'] = getenv('REQUEST_METHOD') ?: 'GET';
$_SERVER['SCRIPT_FILENAME'] = $file;

if ($file === '' || !is_file($file)) {
    fwrite(STDERR, "uploaded script not found\n");
    exit(2);
}

include $file;
