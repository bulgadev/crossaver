# The console sync engine. Console builds (console/switch, console/wiiu)
# compile the sources in src/ directly; this file builds them natively for
# the tests and for tsv-core.
cmake_minimum_required(VERSION 3.16)
project(transaver_core CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
if(NOT CMAKE_BUILD_TYPE)
  set(CMAKE_BUILD_TYPE Debug)
endif()

add_library(transaver_core
  src/client.cpp
  src/engine.cpp
  src/file_log.cpp
  src/folder_store.cpp
  src/http.cpp
  src/json.cpp
  src/manifest.cpp
  src/sha256.cpp
)
target_include_directories(transaver_core PUBLIC include)
# Consoles build with -fno-exceptions -fno-rtti; so do we, to keep the code
# honest about it.
target_compile_options(transaver_core PUBLIC -fno-exceptions -fno-rtti -Wall -Wextra -Wpedantic)

option(TSV_SANITIZE "Build with address and undefined-behaviour sanitizers" ON)
if(TSV_SANITIZE)
  target_compile_options(transaver_core PUBLIC -fsanitize=address,undefined -fno-omit-frame-pointer)
  target_link_options(transaver_core PUBLIC -fsanitize=address,undefined)
endif()

add_executable(tsv-core tools/tsv-core.cpp)
target_link_libraries(tsv-core transaver_core)

enable_testing()
add_executable(core_test tests/core_test.cpp)
target_link_libraries(core_test transaver_core)
add_test(NAME core_test COMMAND core_test)

# Cross-check against the Go server and engine, when Go is installed.
find_program(GO_EXECUTABLE go)
if(GO_EXECUTABLE)
  add_test(NAME interop
    COMMAND ${GO_EXECUTABLE} test -count=1 ./test/coreinterop
    WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR}/../..)
  set_tests_properties(interop PROPERTIES ENVIRONMENT "TSV_CORE_BIN=$<TARGET_FILE:tsv-core>")
endif()
