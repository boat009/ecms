import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:http/http.dart' as http;
import 'package:http_parser/http_parser.dart';

/// ข้อผิดพลาดที่มีข้อความภาษาไทยพร้อมแสดง
abstract class AppException implements Exception {
  String get message;
}

class OfflineException extends AppException {
  @override
  String get message => 'ติดต่อเซิร์ฟเวอร์ไม่ได้ โปรดตรวจสัญญาณแล้วลองใหม่';
}

class SessionExpiredException extends AppException {
  @override
  String get message => 'หมดเวลาเข้าสู่ระบบ โปรดเข้าสู่ระบบใหม่';
}

class ApiException extends AppException {
  ApiException(this.status, this.code, this.message, this.fields);
  final int status;
  final String code;
  @override
  final String message;
  final Map<String, String> fields;

  /// ข้อความรายช่องแทนข้อความรวม เพราะบอกได้ชัดกว่าว่าต้องแก้อะไร
  List<String> get details => fields.isEmpty ? [message] : fields.values.toList();

  @override
  String toString() => 'ApiException($status $code $message $fields)';
}

/// ข้อความสำหรับผู้ใช้ของข้อผิดพลาดใดก็ได้
String errorText(Object e) => switch (e) {
  ApiException() => e.details.join('\n'),
  AppException() => e.message,
  _ => 'แอปขัดข้อง โปรดลองใหม่',
};

class Api {
  Api(this.base, this._http);

  final Uri base;
  final http.Client _http;

  String? token;

  /// เรียกเมื่อเซิร์ฟเวอร์ตอบ 401 คืน true เมื่อปลุก session ได้และควรลองใหม่
  Future<bool> Function()? onUnauthorized;
  Future<void> Function(DateTime serverTime)? onServerTime;

  final ValueNotifier<bool> online = ValueNotifier(true);

  static const _timeout = Duration(seconds: 20);
  static const _uploadTimeout = Duration(seconds: 90);

  Future<dynamic> get(String path) => _json('GET', path);
  Future<dynamic> post(String path, Object? body, {String? idempotencyKey, bool retryUnauthorized = true}) =>
      _json('POST', path, body: body, idempotencyKey: idempotencyKey, retryUnauthorized: retryUnauthorized);
  Future<dynamic> put(String path, Object body) => _json('PUT', path, body: body);
  Future<void> delete(String path) => _json('DELETE', path);

  /// ข้อความ JSON ดิบ ใช้เก็บลงเครื่องเพื่อเปิดดูตอนออฟไลน์
  Future<String> getText(String path) async => utf8.decode((await _send('GET', path)).bodyBytes);
  Future<Uint8List> getBytes(String path) async => (await _send('GET', path)).bodyBytes;

  Future<void> putPhoto(String path, Map<String, dynamic> meta, Uint8List file) => _attempt(
    () => http.MultipartRequest('PUT', base.resolve(path))
      ..files.add(http.MultipartFile.fromString('meta', jsonEncode(meta), contentType: MediaType('application', 'json')))
      ..files.add(http.MultipartFile.fromBytes('file', file, filename: 'photo.jpg', contentType: MediaType('image', 'jpeg'))),
    timeout: _uploadTimeout,
  );

  Future<dynamic> _json(String method, String path, {Object? body, String? idempotencyKey, bool retryUnauthorized = true}) async {
    final res = await _send(method, path, body: body, idempotencyKey: idempotencyKey, retryUnauthorized: retryUnauthorized);
    return res.bodyBytes.isEmpty ? null : jsonDecode(utf8.decode(res.bodyBytes));
  }

  Future<http.Response> _send(String method, String path, {Object? body, String? idempotencyKey, bool retryUnauthorized = true}) => _attempt(() {
    final r = http.Request(method, base.resolve(path));
    if (idempotencyKey != null) r.headers['Idempotency-Key'] = idempotencyKey;
    if (body != null) {
      r.headers['Content-Type'] = 'application/json';
      r.bodyBytes = utf8.encode(jsonEncode(body));
    }
    return r;
  }, retryUnauthorized: retryUnauthorized);

  Future<http.Response> _attempt(http.BaseRequest Function() build, {Duration timeout = _timeout, bool retryUnauthorized = true}) async {
    var res = await _once(build(), timeout);
    if (res.statusCode == HttpStatus.unauthorized && retryUnauthorized && await (onUnauthorized?.call() ?? Future.value(false))) {
      res = await _once(build(), timeout);
    }
    if (res.statusCode < 400) return res;
    throw _error(res);
  }

  Future<http.Response> _once(http.BaseRequest request, Duration timeout) async {
    // หน้าจอเรียกจาก initState ได้ ถ้าต่อไม่ติดทันที online ต้องไม่เปลี่ยนระหว่างที่ยัง build อยู่
    await Future<void>.value();
    if (token != null) request.headers['Authorization'] = 'Bearer $token';
    final http.Response res;
    try {
      res = await http.Response.fromStream(await _http.send(request)).timeout(timeout);
    } on Exception catch (e) {
      if (e is! SocketException && e is! TimeoutException && e is! http.ClientException && e is! TlsException) rethrow;
      online.value = false;
      throw OfflineException();
    }
    final date = res.headers['date'];
    if (date != null) await onServerTime?.call(HttpDate.parse(date));
    online.value = true;
    return res;
  }

  static AppException _error(http.Response res) {
    // proxy หรือ load balancer ตอบแทน API ตอนระบบปิดปรับปรุง ถือว่าติดต่อไม่ได้เพื่อให้คิวรอส่งใหม่
    if (res.statusCode == 502 || res.statusCode == 503 || res.statusCode == 504) return OfflineException();
    try {
      final j = jsonDecode(utf8.decode(res.bodyBytes)) as Map<String, dynamic>;
      final code = j['code'] as String;
      if (res.statusCode == HttpStatus.unauthorized && code == 'UNAUTHENTICATED') return SessionExpiredException();
      return ApiException(res.statusCode, code, j['message'] as String, {...?(j['fields'] as Map<String, dynamic>?)?.cast<String, String>()});
    } on Object {
      return ApiException(res.statusCode, 'UNKNOWN', 'เซิร์ฟเวอร์ตอบผิดรูปแบบ (${res.statusCode})', const {});
    }
  }
}
