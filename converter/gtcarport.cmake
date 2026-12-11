# Loaded into GT4 Revisited's own CMake project (CMAKE_PROJECT_GT4Revisited_INCLUDE): adds the gtcarport program,
# linked with GT4 Revisited's engine library, once the project's own targets exist.
set(GTCARPORT_SOURCE ${CMAKE_CURRENT_LIST_DIR}/gtcarport.cpp ${CMAKE_CURRENT_LIST_DIR}/gt3togt4.cpp ${CMAKE_CURRENT_LIST_DIR}/render.cpp
    ${CMAKE_CURRENT_LIST_DIR}/lighting.cpp ${CMAKE_CURRENT_LIST_DIR}/pcsx2.cpp ${CMAKE_CURRENT_LIST_DIR}/courses.cpp)
function(gtcarport_add)
  if(ANDROID)
    # Android runs no programs of an app's own: there the converter is a library (libgtcarport.so) the app calls
    # (gtcarport_run, with the program's arguments).
    add_library(gtcarport SHARED ${GTCARPORT_SOURCE})
    target_compile_definitions(gtcarport PRIVATE GTCARPORT_LIBRARY)
    # Only gtcarport_run is exported: SDL's JNI_OnLoad, linked in statically, stays hidden, so loading the library
    # never starts SDL's Java side.
    target_link_options(gtcarport PRIVATE -Wl,--exclude-libs,ALL)
  else()
    add_executable(gtcarport ${GTCARPORT_SOURCE})
  endif()
  target_link_libraries(gtcarport PRIVATE gt4r_engine)
  if(NOT ANDROID)
    add_executable(gtcarport_conversion_tests EXCLUDE_FROM_ALL
      ${CMAKE_CURRENT_FUNCTION_LIST_DIR}/tests/conversion.cpp ${CMAKE_CURRENT_FUNCTION_LIST_DIR}/lighting.cpp)
    target_link_libraries(gtcarport_conversion_tests PRIVATE gt4r_engine)
  endif()
endfunction()
cmake_language(DEFER DIRECTORY ${CMAKE_SOURCE_DIR} CALL gtcarport_add)
