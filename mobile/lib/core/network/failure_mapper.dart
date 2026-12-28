import 'dart:io';

import 'package:dio/dio.dart';
import 'package:lapak/core/error/failure.dart';

/// The single place a Dio error becomes a [Failure].
Failure failureFromDio(DioException e) => switch (e.type) {
  DioExceptionType.connectionTimeout ||
  DioExceptionType.sendTimeout ||
  DioExceptionType.receiveTimeout ||
  DioExceptionType.connectionError => const NetworkFailure(),
  DioExceptionType.badResponse => _fromResponse(e.response),
  // Dio reports a connection lost mid-response as unknown.
  DioExceptionType.unknown
      when e.error is SocketException || e.error is HttpException =>
    const NetworkFailure(),
  DioExceptionType.unknown ||
  DioExceptionType.badCertificate ||
  DioExceptionType.cancel ||
  DioExceptionType.transformTimeout => const UnexpectedFailure(),
};

/// Reads the `Problem` schema in api/openapi.yaml.
Failure _fromResponse(Response<Object?>? response) {
  if (response?.data
      case {'status': final int status, 'code': final String code} &&
          final Map<Object?, Object?> problem) {
    final retryAfter = int.tryParse(
      response?.headers.value('retry-after') ?? '',
    );
    return ApiFailure(
      status: status,
      code: code,
      detail: _string(problem['detail']),
      traceId: _string(problem['traceId']),
      fieldErrors: _fieldErrors(problem['errors']),
      retryAfter: retryAfter == null ? null : Duration(seconds: retryAfter),
    );
  }
  return const UnexpectedFailure();
}

String? _string(Object? value) => value is String ? value : null;

List<FieldError> _fieldErrors(Object? errors) => [
  if (errors is List<Object?>)
    for (final error in errors)
      if (error case {
        'field': final String field,
        'code': final String code,
        'message': final String message,
      })
        FieldError(field: field, code: code, message: message),
];
