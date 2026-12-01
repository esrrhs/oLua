local function f()
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        sum=sum+rec.x+#rec
        sum=sum+rec.y+#rec
    end
    return sum
end
return f()
