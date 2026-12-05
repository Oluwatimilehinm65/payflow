package main

import ( "fmt" );	

var num int = 10;
var teachers = map[string]string{
	"Math": "Mr. Smith",
	"Science": "Ms. Johnson",
	"History": "Mr. Brown",
}

func main() {
	fmt.Printf("Number: %d\n", num)

	for subject, teacher := range teachers {
		fmt.Printf("Subject: %s, Teacher: %s\n", subject, teacher);
		_ = num;
	}
}
