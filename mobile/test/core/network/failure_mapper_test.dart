import 'dart:io';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lapak/core/error/failure.dart';
import 'package:lapak/core/network/failure_mapper.dart';

class _FakeAdapter implements HttpClientAdapter {
  new(this.respond);

  final ResponseBody Function(RequestOptions options) respond;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async => respond(options);

  @override
  void close({bool force = false}) {}
}

/// Sends a request through a real [Dio], so its decoding is covered too.
Future<Failure> _failureFor(
  ResponseBody Function(RequestOptions options) respond,
) async {
  final dio = Dio()..httpClientAdapter = _FakeAdapter(respond);
  try {
    await dio.get<Object?>('http://localhost/v1/test');
  } on DioException catch (e) {
    return failureFromDio(e);
  }
  fail('Expected the request to fail');
}

ResponseBody _problem(
  int status,
  String body, {
  Map<String, List<String>> headers = const {},
}) => ResponseBody.fromString(
  body,
  status,
  headers: {
    Headers.contentTypeHeader: ['application/problem+json'],
    ...headers,
  },
);

void main() {
  group('failureFromDio', () {
    test('maps a problem with field errors', () async {
      final failure = await _failureFor(
        (_) => _problem(422, '''
{
  "type": "https://api.example.com/problems/validation-error",
  "title": "Validation failed",
  "status": 422,
  "code": "VALIDATION_ERROR",
  "detail": "Check the form.",
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
  "errors": [
    {"field": "email", "code": "INVALID_FORMAT", "message": "Must be valid."},
    {"field": "password", "code": "TOO_SHORT", "message": "Too short."}
  ]
}'''),
      );

      failure as ApiFailure;
      expect(failure.status, 422);
      expect(failure.code, 'VALIDATION_ERROR');
      expect(failure.detail, 'Check the form.');
      expect(failure.traceId, '4bf92f3577b34da6a3ce929d0e0e4736');
      expect(failure.fieldErrors.map((e) => (e.field, e.code, e.message)), [
        ('email', 'INVALID_FORMAT', 'Must be valid.'),
        ('password', 'TOO_SHORT', 'Too short.'),
      ]);
    });

    test('maps a problem without optional members', () async {
      final failure = await _failureFor(
        (_) => _problem(
          404,
          '{"type":"x","title":"Not Found","status":404, '
          '"code":"PRODUCT_NOT_FOUND"}',
        ),
      );

      failure as ApiFailure;
      expect(failure.status, 404);
      expect(failure.code, 'PRODUCT_NOT_FOUND');
      expect(failure.detail, isNull);
      expect(failure.traceId, isNull);
      expect(failure.fieldErrors, isEmpty);
      expect(failure.retryAfter, isNull);
    });

    test('reads Retry-After when rate limited', () async {
      final failure = await _failureFor(
        (_) => _problem(
          429,
          '{"type":"x","title":"Too Many Requests","status":429, '
          '"code":"RATE_LIMITED"}',
          headers: {
            'retry-after': ['30'],
          },
        ),
      );

      expect((failure as ApiFailure).retryAfter, const Duration(seconds: 30));
    });

    final unreadable = {
      'HTML from a proxy': ResponseBody.fromString(
        '<html>Bad Gateway</html>',
        502,
        headers: {
          Headers.contentTypeHeader: ['text/html'],
        },
      ),
      'a problem without a code': _problem(500, '{"status":500}'),
      'malformed JSON': _problem(500, '{'),
    };
    for (final MapEntry(key: name, value: body) in unreadable.entries) {
      test('maps $name to UnexpectedFailure', () async {
        expect(await _failureFor((_) => body), isA<UnexpectedFailure>());
      });
    }

    for (final type in [
      DioExceptionType.connectionError,
      DioExceptionType.connectionTimeout,
      DioExceptionType.sendTimeout,
      DioExceptionType.receiveTimeout,
    ]) {
      test('maps ${type.name} to NetworkFailure', () async {
        final failure = await _failureFor(
          (options) => throw DioException(requestOptions: options, type: type),
        );
        expect(failure, isA<NetworkFailure>());
      });
    }

    test('maps a dropped connection to NetworkFailure', () async {
      final failure = await _failureFor(
        (_) => throw const HttpException('Connection closed'),
      );
      expect(failure, isA<NetworkFailure>());
    });

    test('maps a bad certificate to UnexpectedFailure', () async {
      final failure = await _failureFor(
        (options) => throw DioException(
          requestOptions: options,
          type: DioExceptionType.badCertificate,
        ),
      );
      expect(failure, isA<UnexpectedFailure>());
    });
  });
}
