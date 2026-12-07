# The console sync engine. Console builds (console/switch, console/wiiu)
# compile the sources in src/ directly; this file builds them natively for
# the tests and for cxs-core.
cmake_minimum_required(VERSION 3.16)
project(crossaver_core CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
if(NOT CMAKE_BUILD_TYPE)
  set(CMAKE_BUILD_TYPE Debug)
endif()

add_library(crossaver_core
  src/ca_bundle.cpp
  src/client.cpp
  src/engine.cpp
  src/file_log.cpp
  src/folder_store.cpp
  src/http.cpp
  src/json.cpp
  src/manifest.cpp
  src/sha256.cpp
  src/tls.cpp
)
target_include_directories(crossaver_core PUBLIC include)

# HTTPS, with mbedTLS 2.28 (Debian and Ubuntu: libmbedtls-dev). The
# Switch build has it too; the Wii U's doesn't yet.
option(CXS_TLS "Build HTTPS support with mbedTLS" ON)
if(CXS_TLS)
  find_path(MBEDTLS_INCLUDE_DIR mbedtls/ssl.h)
  find_library(MBEDTLS_LIB mbedtls)
  find_library(MBEDX509_LIB mbedx509)
  find_library(MBEDCRYPTO_LIB mbedcrypto)
  if(NOT MBEDTLS_INCLUDE_DIR OR NOT MBEDTLS_LIB OR NOT MBEDX509_LIB OR NOT MBEDCRYPTO_LIB)
    message(FATAL_ERROR "mbedTLS not found. Install it (libmbedtls-dev), or configure with -DCXS_TLS=OFF")
  endif()
  target_compile_definitions(crossaver_core PUBLIC CXS_TLS)
  target_include_directories(crossaver_core PRIVATE ${MBEDTLS_INCLUDE_DIR})
  target_link_libraries(crossaver_core PUBLIC ${MBEDTLS_LIB} ${MBEDX509_LIB} ${MBEDCRYPTO_LIB})
endif()
# Consoles build with -fno-exceptions -fno-rtti; so do we, to keep the code
# honest about it.
target_compile_options(crossaver_core PUBLIC -fno-exceptions -fno-rtti -Wall -Wextra -Wpedantic)

option(CXS_SANITIZE "Build with address and undefined-behaviour sanitizers" ON)
if(CXS_SANITIZE)
  target_compile_options(crossaver_core PUBLIC -fsanitize=address,undefined -fno-omit-frame-pointer)
  target_link_options(crossaver_core PUBLIC -fsanitize=address,undefined)
endif()

add_executable(cxs-core tools/cxs-core.cpp)
target_link_libraries(cxs-core crossaver_core)

enable_testing()
add_executable(core_test tests/core_test.cpp)
target_link_libraries(core_test crossaver_core)
add_test(NAME core_test COMMAND core_test)

# Cross-check against the Go server and engine, when Go is installed.
find_program(GO_EXECUTABLE go)
if(GO_EXECUTABLE)
  add_test(NAME interop
    COMMAND ${GO_EXECUTABLE} test -count=1 ./test/coreinterop
    WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR}/../..)
  set_tests_properties(interop PROPERTIES ENVIRONMENT "CXS_CORE_BIN=$<TARGET_FILE:cxs-core>")
endif()
