# Loaded into GT4 Revisited's own CMake project (CMAKE_PROJECT_GT4Revisited_INCLUDE): adds the gtcarport program,
# linked with GT4 Revisited's engine library, once the project's own targets exist.
set(GTCARPORT_SOURCE ${CMAKE_CURRENT_LIST_DIR}/gtcarport.cpp ${CMAKE_CURRENT_LIST_DIR}/gt3togt4.cpp ${CMAKE_CURRENT_LIST_DIR}/render.cpp)
function(gtcarport_add)
  add_executable(gtcarport ${GTCARPORT_SOURCE})
  target_link_libraries(gtcarport PRIVATE gt4r_engine)
endfunction()
cmake_language(DEFER DIRECTORY ${CMAKE_SOURCE_DIR} CALL gtcarport_add)
