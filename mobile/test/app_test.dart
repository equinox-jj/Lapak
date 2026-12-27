import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lapak/app/app.dart';

void main() {
  testWidgets('app starts', (tester) async {
    await tester.pumpWidget(const ProviderScope(child: LapakApp()));
    await tester.pumpAndSettle();
    expect(find.text('Lapak'), findsOneWidget);
  });
}
