/// Why an operation failed, in terms the UI can act on.
sealed class Failure {
  const new();
}

/// The API could not be reached or did not answer in time.
final class NetworkFailure extends Failure {
  const new();
}

/// The API refused the request with a problem details response.
final class ApiFailure extends Failure {
  const new({
    required this.status,
    required this.code,
    this.detail,
    this.traceId,
    this.fieldErrors = const [],
    this.retryAfter,
  });

  final int status;

  /// One of the codes in section 2 of docs/backend/03-api-spec.md.
  final String code;
  final String? detail;
  final String? traceId;
  final List<FieldError> fieldErrors;

  /// How long to wait before trying again, when rate limited.
  final Duration? retryAfter;
}

/// Anything else, such as a response that does not follow the contract.
final class UnexpectedFailure extends Failure {
  const new();
}

/// One invalid field in a `VALIDATION_ERROR`.
final class FieldError {
  const new({required this.field, required this.code, required this.message});

  final String field;
  final String code;
  final String message;
}
