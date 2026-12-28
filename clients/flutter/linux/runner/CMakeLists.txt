cmake_minimum_required(VERSION 3.13)
project(runner LANGUAGES CXX)

# Define the application target. To change its name, change BINARY_NAME in the
# top-level CMakeLists.txt, not the value here, or `flutter run` will no longer
# work.
#
# Any new source files that you add to the application should be added here.
add_executable(${BINARY_NAME}
  "main.cc"
  "my_application.cc"
  "${FLUTTER_MANAGED_DIR}/generated_plugin_registrant.cc"
)

# Apply the standard set of build settings. This can be removed for applications
# that need different build settings.
apply_standard_settings(${BINARY_NAME})

# Add preprocessor definitions for the application ID.
add_definitions(-DAPPLICATION_ID="${APPLICATION_ID}")

# Add dependency libraries. Add any application-specific dependencies here.
# Put the system GCC unwinder (libgcc_s, _Unwind_RaiseException@@GCC_3.0) BEFORE
# libflutter_linux_gtk.so in DT_NEEDED. libmpv loads libluajit (which links libgcc_s
# and handles Lua pcall errors via _Unwind_RaiseException). If Flutter engine's
# bundled LLVM unwinder is earlier in DT_NEEDED it interposes on libluajit's call
# and segfaults on Lua errors. Resolving _Unwind_RaiseException from libgcc_s first
# keeps libmpv's Lua scripts and pcall working normally. (Linux ELF only; Windows
# uses SEH, not ELF _Unwind_RaiseException interposition.)
target_link_libraries(${BINARY_NAME} PRIVATE "-Wl,--no-as-needed" "gcc_s" "-Wl,--as-needed")
target_link_libraries(${BINARY_NAME} PRIVATE flutter)
target_link_libraries(${BINARY_NAME} PRIVATE PkgConfig::GTK)

target_include_directories(${BINARY_NAME} PRIVATE "${CMAKE_SOURCE_DIR}")
