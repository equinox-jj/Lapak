import 'package:dio/dio.dart';
import 'package:riverpod_annotation/riverpod_annotation.dart';

part 'dio.g.dart';

/// Override with `--dart-define=API_URL=...`.
const _apiUrl = String.fromEnvironment(
  'API_URL',
  defaultValue: 'http://localhost:8090',
);

@Riverpod(keepAlive: true)
Dio dio(Ref ref) {
  const timeout = Duration(seconds: 10);
  final dio = Dio(
    BaseOptions(
      baseUrl: _apiUrl,
      connectTimeout: timeout,
      sendTimeout: timeout,
      receiveTimeout: timeout,
    ),
  );
  ref.onDispose(dio.close);
  return dio;
}
