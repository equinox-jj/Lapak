import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:lapak/app/router.dart';
import 'package:lapak/app/theme.dart';
import 'package:material_ui/material_ui.dart';

class LapakApp extends ConsumerWidget {
  const new({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return MaterialApp.router(
      title: 'Lapak',
      theme: lapakTheme,
      routerConfig: ref.watch(routerProvider),
    );
  }
}
