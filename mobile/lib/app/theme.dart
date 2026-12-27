import 'package:material_ui/material_ui.dart';

/// Tokens from docs/frontend/03-design-system.md. Light mode only in version 1.
abstract final class LapakColors {
  static const tarp = Color(0xFF1D45C9);
  static const tarpDeep = Color(0xFF142F8F);

  /// Price tags and the waiting mark only.
  static const tag = Color(0xFFFFD02B);
  static const ink = Color(0xFF0E1643);
  static const muted = Color(0xFF525873);
  static const line = Color(0xFFC9CDDA);
  static const mat = Color(0xFFEEF0F4);
  static const paper = Color(0xFFFFFFFF);
  static const chili = Color(0xFFC41E3A);
  static const leaf = Color(0xFF0B6B43);
}

/// Buttons and inputs. Images, grids and signs have square corners.
const controlRadius = BorderRadius.all(Radius.circular(6));

final lapakTheme = ThemeData(
  fontFamily: 'InstrumentSans',
  scaffoldBackgroundColor: LapakColors.paper,
  splashFactory: NoSplash.splashFactory,
  colorScheme: const ColorScheme.light(
    primary: LapakColors.tarp,
    secondary: LapakColors.tag,
    onSecondary: LapakColors.ink,
    error: LapakColors.chili,
    onSurface: LapakColors.ink,
    onSurfaceVariant: LapakColors.muted,
    outline: LapakColors.ink,
    outlineVariant: LapakColors.line,
  ),
  textTheme: TextTheme(
    displaySmall: _display(30, 750, 1.08),
    headlineMedium: _display(26, 700, 1.1),
    titleLarge: _display(19, 700, 1.2),
    bodyLarge: const TextStyle(fontSize: 16, height: 1.5),
    bodyMedium: const TextStyle(fontSize: 14, height: 1.4),
    labelLarge: const TextStyle(fontSize: 16, fontWeight: FontWeight.w600),
  ).apply(bodyColor: LapakColors.ink, displayColor: LapakColors.ink),
  inputDecorationTheme: const InputDecorationThemeData(
    contentPadding: EdgeInsets.symmetric(horizontal: 12, vertical: 14),
    border: OutlineInputBorder(borderRadius: controlRadius),
    enabledBorder: OutlineInputBorder(borderRadius: controlRadius),
    disabledBorder: OutlineInputBorder(
      borderRadius: controlRadius,
      borderSide: BorderSide(color: LapakColors.line),
    ),
    focusedBorder: OutlineInputBorder(
      borderRadius: controlRadius,
      borderSide: BorderSide(color: LapakColors.ink, width: 3),
    ),
    errorBorder: OutlineInputBorder(
      borderRadius: controlRadius,
      borderSide: BorderSide(color: LapakColors.chili, width: 2),
    ),
    focusedErrorBorder: OutlineInputBorder(
      borderRadius: controlRadius,
      borderSide: BorderSide(color: LapakColors.chili, width: 3),
    ),
    errorMaxLines: 3,
  ),
);

TextStyle _display(double size, double weight, double height) => TextStyle(
  fontFamily: 'BricolageGrotesque',
  fontSize: size,
  height: height,
  fontVariations: [FontVariation.weight(weight)],
);
